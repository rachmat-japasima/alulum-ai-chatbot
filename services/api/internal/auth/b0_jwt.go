// Package auth contains JWT verification and application authentication.
package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jws"
	"github.com/lestrrat-go/jwx/v3/jwt"
)

var (
	ErrB0InvalidToken      = errors.New("invalid identity token")
	ErrB0UnknownKey        = errors.New("unknown signing key")
	ErrB0KeySetUnavailable = errors.New("signing key set unavailable")
	ErrB0IdentityMissing   = errors.New("application identity not provisioned")
	ErrB0IdentityInactive  = errors.New("application identity inactive")
)

const (
	b0MaximumTokenBytes = 8 * 1024
	b0MaximumSessionID  = 128
)

// B0IdentityResolver maps an authenticated Better Auth subject to the durable
// application identity used by Go authorization. The B0 prefix preserves the
// proof provenance while B1 wires the verifier into the application.
type B0IdentityResolver interface {
	ResolveApplicationUser(ctx context.Context, subject string) (uuid.UUID, error)
}

// B0PostgresIdentityResolver is a proof-only resolver over the temporary B0
// application-user table. Production will map users.auth_user_id instead.
type B0PostgresIdentityResolver struct {
	DB *sql.DB
}

func (r B0PostgresIdentityResolver) ResolveApplicationUser(ctx context.Context, subject string) (uuid.UUID, error) {
	if r.DB == nil {
		return uuid.Nil, errors.New("identity database is unavailable")
	}
	parsed, err := uuid.Parse(subject)
	if err != nil || parsed.String() != subject {
		return uuid.Nil, ErrB0IdentityMissing
	}

	var userID uuid.UUID
	var status string
	err = r.DB.QueryRowContext(ctx,
		`SELECT id, status FROM public.b0_application_users WHERE auth_user_id = $1`,
		subject,
	).Scan(&userID, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, ErrB0IdentityMissing
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("resolve application user: %w", err)
	}
	if status != "active" {
		return uuid.Nil, ErrB0IdentityInactive
	}
	return userID, nil
}

// B0JWKSCache fetches a trusted JWKS, caches it briefly, and refreshes once when
// a token names an unknown key ID. It deliberately fails closed on transport,
// parse, or key-shape errors.
type B0JWKSCache struct {
	mu          sync.Mutex
	source      func(context.Context) ([]byte, error)
	ttl         time.Duration
	negativeTTL time.Duration
	now         func() time.Time
	keys        jwk.Set
	fetchedAt   time.Time
	unknown     map[string]time.Time
}

func NewB0JWKSCache(source func(context.Context) ([]byte, error), ttl time.Duration) *B0JWKSCache {
	return &B0JWKSCache{
		source:      source,
		ttl:         ttl,
		negativeTTL: 30 * time.Second,
		now:         time.Now,
		unknown:     make(map[string]time.Time),
	}
}

func (c *B0JWKSCache) key(ctx context.Context, kid string) (jwk.Key, error) {
	if c == nil || c.source == nil {
		return nil, ErrB0KeySetUnavailable
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now()
	if until, rejected := c.unknown[kid]; rejected && now.Before(until) {
		return nil, ErrB0UnknownKey
	}
	delete(c.unknown, kid)
	refreshed := false
	if c.keys == nil || now.Sub(c.fetchedAt) >= c.ttl {
		if err := c.refresh(ctx); err != nil {
			return nil, err
		}
		refreshed = true
	}

	if key, ok := c.keys.LookupKeyID(kid); ok && b0ValidEd25519Key(key) {
		return key, nil
	}
	if refreshed {
		if c.negativeTTL > 0 {
			c.unknown[kid] = now.Add(c.negativeTTL)
		}
		return nil, ErrB0UnknownKey
	}

	// A key can rotate between cache loads. Refresh once on an unknown kid.
	if err := c.refresh(ctx); err != nil {
		return nil, err
	}
	key, ok := c.keys.LookupKeyID(kid)
	if !ok {
		if c.negativeTTL > 0 {
			c.unknown[kid] = now.Add(c.negativeTTL)
		}
		return nil, ErrB0UnknownKey
	}
	if !b0ValidEd25519Key(key) {
		return nil, ErrB0InvalidToken
	}
	return key, nil
}

func (c *B0JWKSCache) refresh(ctx context.Context) error {
	raw, err := c.source(ctx)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrB0KeySetUnavailable, err)
	}
	set, err := jwk.Parse(raw)
	if err != nil || set.Len() == 0 {
		return ErrB0KeySetUnavailable
	}
	c.keys = set
	c.fetchedAt = c.now()
	return nil
}

func b0ValidEd25519Key(key jwk.Key) bool {
	if key.KeyType() != jwa.OKP() {
		return false
	}
	alg, ok := key.Algorithm()
	if !ok || alg != jwa.EdDSA() {
		return false
	}
	publicKey, ok := key.(jwk.OKPPublicKey)
	if !ok {
		return false
	}
	curve, ok := publicKey.Crv()
	return ok && curve == jwa.Ed25519()
}

// B0VerifiedIdentity contains only values derived from a verified assertion.
// Application roles and unit scopes are intentionally absent.
type B0VerifiedIdentity struct {
	ApplicationUserID uuid.UUID
	AuthSubject       string
	SessionID         string
	MFAEnrolled       bool
	IssuedAt          time.Time
	ExpiresAt         time.Time
	KeyID             string
}

type B0JWTVerifier struct {
	Issuer      string
	Audience    string
	MaxLifetime time.Duration
	ClockSkew   time.Duration
	Keys        *B0JWKSCache
	Identity    B0IdentityResolver
	Now         func() time.Time
}

func (v B0JWTVerifier) Verify(ctx context.Context, rawToken string) (B0VerifiedIdentity, error) {
	if len(rawToken) == 0 || len(rawToken) > b0MaximumTokenBytes {
		return B0VerifiedIdentity{}, ErrB0InvalidToken
	}
	if v.Issuer == "" || v.Audience == "" || v.MaxLifetime <= 0 || v.Keys == nil || v.Identity == nil {
		return B0VerifiedIdentity{}, errors.New("incomplete JWT verifier configuration")
	}

	message, err := jws.Parse([]byte(rawToken), jws.WithCompact())
	if err != nil || len(message.Signatures()) != 1 {
		return B0VerifiedIdentity{}, ErrB0InvalidToken
	}
	signature := message.Signatures()[0]
	if len(signature.Signature()) == 0 {
		return B0VerifiedIdentity{}, ErrB0InvalidToken
	}
	headers := signature.ProtectedHeaders()
	algorithm, ok := headers.Algorithm()
	if !ok || algorithm != jwa.EdDSA() {
		return B0VerifiedIdentity{}, ErrB0InvalidToken
	}
	kid, ok := headers.KeyID()
	if !ok || strings.TrimSpace(kid) == "" {
		return B0VerifiedIdentity{}, ErrB0InvalidToken
	}
	if _, present := headers.JWK(); present {
		return B0VerifiedIdentity{}, ErrB0InvalidToken
	}
	if _, present := headers.JWKSetURL(); present {
		return B0VerifiedIdentity{}, ErrB0InvalidToken
	}
	if _, present := headers.X509URL(); present {
		return B0VerifiedIdentity{}, ErrB0InvalidToken
	}

	key, err := v.Keys.key(ctx, kid)
	if err != nil {
		return B0VerifiedIdentity{}, err
	}
	payload, err := jws.Verify(
		[]byte(rawToken),
		jws.WithKey(jwa.EdDSA(), key),
		jws.WithAlgorithmMatch(true),
		jws.WithContext(ctx),
	)
	if err != nil {
		return B0VerifiedIdentity{}, fmt.Errorf("%w: signature", ErrB0InvalidToken)
	}
	if b0HasDuplicateJSONKeys(payload) {
		return B0VerifiedIdentity{}, ErrB0InvalidToken
	}

	token, err := jwt.ParseInsecure(payload)
	if err != nil {
		return B0VerifiedIdentity{}, ErrB0InvalidToken
	}
	now := time.Now()
	if v.Now != nil {
		now = v.Now()
	}

	issuer, ok := token.Issuer()
	if !ok || issuer != v.Issuer {
		return B0VerifiedIdentity{}, ErrB0InvalidToken
	}
	audience, ok := token.Audience()
	if !ok || len(audience) != 1 || audience[0] != v.Audience {
		return B0VerifiedIdentity{}, ErrB0InvalidToken
	}
	subject, ok := token.Subject()
	if !ok {
		return B0VerifiedIdentity{}, ErrB0InvalidToken
	}
	parsedSubject, err := uuid.Parse(subject)
	if err != nil || parsedSubject.String() != subject {
		return B0VerifiedIdentity{}, ErrB0InvalidToken
	}
	issuedAt, ok := token.IssuedAt()
	if !ok {
		return B0VerifiedIdentity{}, ErrB0InvalidToken
	}
	expiresAt, ok := token.Expiration()
	if !ok || !expiresAt.After(now) {
		return B0VerifiedIdentity{}, ErrB0InvalidToken
	}
	if issuedAt.After(now.Add(v.ClockSkew)) {
		return B0VerifiedIdentity{}, ErrB0InvalidToken
	}
	if notBefore, present := token.NotBefore(); present && notBefore.After(now.Add(v.ClockSkew)) {
		return B0VerifiedIdentity{}, ErrB0InvalidToken
	}
	if !expiresAt.After(issuedAt) || expiresAt.Sub(issuedAt) > v.MaxLifetime {
		return B0VerifiedIdentity{}, ErrB0InvalidToken
	}

	var sessionID string
	if err := token.Get("sid", &sessionID); err != nil || sessionID == "" || len(sessionID) > b0MaximumSessionID {
		return B0VerifiedIdentity{}, ErrB0InvalidToken
	}
	var mfaEnrolled bool
	if err := token.Get("mfa", &mfaEnrolled); err != nil {
		return B0VerifiedIdentity{}, ErrB0InvalidToken
	}

	applicationUserID, err := v.Identity.ResolveApplicationUser(ctx, subject)
	if err != nil {
		return B0VerifiedIdentity{}, err
	}
	return B0VerifiedIdentity{
		ApplicationUserID: applicationUserID,
		AuthSubject:       subject,
		SessionID:         sessionID,
		MFAEnrolled:       mfaEnrolled,
		IssuedAt:          issuedAt,
		ExpiresAt:         expiresAt,
		KeyID:             kid,
	}, nil
}

func b0HasDuplicateJSONKeys(raw []byte) bool {
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	type frame struct {
		object    bool
		expectKey bool
		keys      map[string]struct{}
	}
	stack := make([]frame, 0, 4)
	seenRoot := false
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return !seenRoot
		}
		if err != nil {
			return true
		}
		switch value := token.(type) {
		case json.Delim:
			switch value {
			case '{':
				if len(stack) == 0 {
					if seenRoot {
						return true
					}
					seenRoot = true
				}
				stack = append(stack, frame{object: true, expectKey: true, keys: map[string]struct{}{}})
			case '[':
				if len(stack) == 0 {
					return true
				}
				stack = append(stack, frame{})
			case '}', ']':
				if len(stack) == 0 {
					return true
				}
				stack = stack[:len(stack)-1]
				if len(stack) > 0 && stack[len(stack)-1].object {
					stack[len(stack)-1].expectKey = true
				}
			}
		case string:
			if len(stack) == 0 {
				return true
			}
			if !stack[len(stack)-1].object {
				continue
			}
			if stack[len(stack)-1].expectKey {
				if _, duplicate := stack[len(stack)-1].keys[value]; duplicate {
					return true
				}
				stack[len(stack)-1].keys[value] = struct{}{}
				stack[len(stack)-1].expectKey = false
			} else {
				stack[len(stack)-1].expectKey = true
			}
		default:
			if len(stack) == 0 {
				return true
			}
			if len(stack) > 0 && stack[len(stack)-1].object {
				stack[len(stack)-1].expectKey = true
			}
		}
	}
}

func NewB0HTTPJWKSSource(client *http.Client, url string) func(context.Context) ([]byte, error) {
	return func(ctx context.Context) ([]byte, error) {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		response, err := client.Do(request)
		if err != nil {
			return nil, err
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("JWKS status %d", response.StatusCode)
		}
		return io.ReadAll(io.LimitReader(response.Body, 64*1024))
	}
}
