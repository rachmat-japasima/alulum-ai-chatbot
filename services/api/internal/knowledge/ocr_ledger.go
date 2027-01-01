package knowledge

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// OCR cost accounting uses exact decimal arithmetic at 10 decimal places
// (matching numeric(18,10) ledger columns). Values are held as signed int64
// counts of 1e-10 USD; metadata aggregates round half-up once to 6 decimals.
const (
	ocrCostScaleDigits = 10
	ocrCostScale       = int64(10_000_000_000)
	ocrMaxLedgerUSD    = int64(10_000_000_000_000_000) // 1,000,000.0000000000 USD
)

const (
	OCRProviderOperationDeepSeek   = "tools_ocr_text_recognition"
	OCRProviderOperationNeuralwatt = "chat_completions_vision_ocr"
)

// ErrOCRCostLimit signals a fail-closed pre-provider cost/ledger block.
var ErrOCRCostLimit = errors.New("ocr cost limit")

type OCRRateCard struct {
	InputUSDPerMillion       string
	CachedInputUSDPerMillion string
	OutputUSDPerMillion      string
	EnergyUSDPerKWh          string
	FlexMultiplier           string
	MonthlyCostCapUSD        string
	PageCostReservationUSD   string
	CostAlertUSD             string
}

type parsedOCRRateCard struct {
	input, cached, output, energy, multiplier *big.Rat
	monthlyCap, pageReservation               *big.Rat
}

func parseDecimalRat(name, raw string) (*big.Rat, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("%s is required", name)
	}
	if strings.ContainsAny(raw, "eE") {
		return nil, fmt.Errorf("%s must be a plain decimal", name)
	}
	rat, ok := new(big.Rat).SetString(raw)
	if !ok || rat.Sign() < 0 {
		return nil, fmt.Errorf("%s must be a non-negative decimal", name)
	}
	return rat, nil
}

func parseOCRRateCard(card OCRRateCard) (parsedOCRRateCard, error) {
	var out parsedOCRRateCard
	var err error
	if out.input, err = parseDecimalRat("KNOWLEDGE_OCR_INPUT_USD_PER_MILLION", card.InputUSDPerMillion); err != nil {
		return parsedOCRRateCard{}, err
	}
	if out.cached, err = parseDecimalRat("KNOWLEDGE_OCR_CACHED_INPUT_USD_PER_MILLION", card.CachedInputUSDPerMillion); err != nil {
		return parsedOCRRateCard{}, err
	}
	if out.output, err = parseDecimalRat("KNOWLEDGE_OCR_OUTPUT_USD_PER_MILLION", card.OutputUSDPerMillion); err != nil {
		return parsedOCRRateCard{}, err
	}
	if out.energy, err = parseDecimalRat("KNOWLEDGE_OCR_ENERGY_USD_PER_KWH", card.EnergyUSDPerKWh); err != nil {
		return parsedOCRRateCard{}, err
	}
	if out.multiplier, err = parseDecimalRat("KNOWLEDGE_OCR_FLEX_MULTIPLIER", card.FlexMultiplier); err != nil {
		return parsedOCRRateCard{}, err
	}
	if out.multiplier.Sign() <= 0 || out.multiplier.Cmp(big.NewRat(1, 1)) > 0 {
		return parsedOCRRateCard{}, fmt.Errorf("KNOWLEDGE_OCR_FLEX_MULTIPLIER must be positive and not exceed 1")
	}
	for _, item := range []struct {
		name string
		raw  string
		dst  **big.Rat
	}{
		{"KNOWLEDGE_OCR_MONTHLY_COST_CAP_USD", card.MonthlyCostCapUSD, &out.monthlyCap},
		{"KNOWLEDGE_OCR_PAGE_COST_RESERVATION_USD", card.PageCostReservationUSD, &out.pageReservation},
	} {
		value, parseErr := parseDecimalRat(item.name, item.raw)
		if parseErr != nil || value.Sign() <= 0 {
			return parsedOCRRateCard{}, fmt.Errorf("%s must be positive", item.name)
		}
		*item.dst = value
	}
	if strings.TrimSpace(card.CostAlertUSD) != "" {
		if value, parseErr := parseDecimalRat("KNOWLEDGE_OCR_COST_ALERT_USD", card.CostAlertUSD); parseErr != nil || value.Sign() <= 0 {
			return parsedOCRRateCard{}, fmt.Errorf("KNOWLEDGE_OCR_COST_ALERT_USD must be positive")
		}
	}
	return out, nil
}

func roundNonNegativeRatToDecimal(r *big.Rat, digits int) (int64, error) {
	if r == nil {
		return 0, errors.New("nil decimal")
	}
	if r.Sign() < 0 {
		return 0, errors.New("negative decimal")
	}
	scaled := new(big.Rat).Mul(r, new(big.Rat).SetInt(pow10Rat(digits)))
	num := scaled.Num()
	den := scaled.Denom()
	quotient, remainder := new(big.Int).QuoRem(num, den, new(big.Int))
	if new(big.Int).Mul(remainder, big.NewInt(2)).Cmp(den) >= 0 {
		quotient.Add(quotient, big.NewInt(1))
	}
	if !quotient.IsInt64() {
		return 0, errors.New("decimal overflow")
	}
	return quotient.Int64(), nil
}

func pow10Rat(digits int) *big.Int {
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(digits)), nil)
}

func roundRatToOCRCost(r *big.Rat) (int64, error) {
	units, err := roundNonNegativeRatToDecimal(r, ocrCostScaleDigits)
	if err != nil {
		return 0, err
	}
	if units < 0 || units > ocrMaxLedgerUSD {
		return 0, errors.New("ocr cost out of range")
	}
	return units, nil
}

func formatOCRCostUnits(units int64) string {
	whole := units / ocrCostScale
	frac := units % ocrCostScale
	if frac < 0 {
		frac = -frac
	}
	return fmt.Sprintf("%d.%010d", whole, frac)
}

// roundOCRCostUnits6 rounds a sum held at 10 decimals half-up to 6 decimals.
func roundOCRCostUnits6(units int64) int64 {
	if units <= 0 {
		return 0
	}
	return (units + 5_000) / 10_000
}

func ocrCostFloat64FromUnits(units int64) float64 {
	return float64(roundOCRCostUnits6(units)) / 1_000_000
}

func (c parsedOCRRateCard) tokenCeilingRat(input, cached, output int64, applyMultiplier bool) *big.Rat {
	if cached < 0 {
		cached = 0
	}
	if cached > input {
		cached = input
	}
	uncached := input - cached
	components := new(big.Rat)
	addToken := func(tokens int64, rate *big.Rat) {
		if tokens <= 0 {
			return
		}
		term := new(big.Rat).Mul(big.NewRat(tokens, 1), rate)
		components.Add(components, term)
	}
	addToken(uncached, c.input)
	addToken(cached, c.cached)
	addToken(output, c.output)
	components.Quo(components, big.NewRat(1_000_000, 1))
	if applyMultiplier {
		components.Mul(components, c.multiplier)
	}
	return components
}

func (c parsedOCRRateCard) energyEstimateRat(energyJoules float64) *big.Rat {
	// kWh = J / 3,600,000. Use the shortest exact decimal representation of the
	// finite float measurement so deterministic fixtures keep exact rational
	// arithmetic at 10 decimal places without early rounding.
	joules, ok := new(big.Rat).SetString(strconv.FormatFloat(energyJoules, 'f', -1, 64))
	if !ok {
		return new(big.Rat)
	}
	kwh := new(big.Rat).Quo(joules, big.NewRat(3_600_000, 1))
	out := new(big.Rat).Mul(kwh, c.energy)
	out.Mul(out, c.multiplier)
	return out
}

func (c parsedOCRRateCard) reservedCostForPage(maxOutputTokens int) (int64, error) {
	// Worst-case standard token ceiling for the configured per-page bounds:
	// the page token cap (10M input tokens) plus configured max output tokens,
	// priced with standard undiscounted rates.
	bound := int64(OCRProviderMaxTokens)
	if maxOutputTokens <= 0 {
		maxOutputTokens = DefaultOCRMaxOutputTokens
	}
	worst := c.tokenCeilingRat(bound, 0, int64(maxOutputTokens), false)
	units, err := roundRatToOCRCost(worst)
	if err != nil {
		return 0, err
	}
	reservation, err := roundRatToOCRCost(c.pageReservation)
	if err != nil {
		return 0, err
	}
	if reservation > units {
		return reservation, nil
	}
	return units, nil
}

func (c parsedOCRRateCard) standardWorstCaseForPage(maxOutputTokens int) (int64, error) {
	if maxOutputTokens <= 0 {
		maxOutputTokens = DefaultOCRMaxOutputTokens
	}
	worst := c.tokenCeilingRat(int64(OCRProviderMaxTokens), 0, int64(maxOutputTokens), false)
	return roundRatToOCRCost(worst)
}

func (c parsedOCRRateCard) standardWorstCaseForUsage(input, cached, output int64) (int64, error) {
	units, err := roundRatToOCRCost(c.tokenCeilingRat(input, cached, output, false))
	if err != nil {
		return 0, err
	}
	return units, nil
}

func validateFiniteNumber(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

// ValidateExtractionOCR enforces the §5.1 provider-conditional metadata
// contract server-side, including cross-field rules JSON Schema cannot express.
func ValidateExtractionOCR(ocr *ExtractionOCR) error {
	if ocr == nil {
		return nil
	}
	if ocr.Purpose != OCRProviderPurpose {
		return errors.New("ocr.purpose must be text_recognition")
	}
	if ocr.Attempts < 1 || ocr.Attempts > 150 || ocr.SucceededPages < 1 || ocr.SucceededPages > 50 {
		return errors.New("ocr attempts/succeeded_pages out of bounds")
	}
	if ocr.InputTokens < 0 || ocr.InputTokens > 500_000_000 || ocr.OutputTokens < 0 || ocr.OutputTokens > 500_000_000 {
		return errors.New("ocr token counts out of bounds")
	}
	switch ocr.Provider {
	case OCRProviderDeepSeek:
		if ocr.Model != "" || ocr.ServiceTier != "" || ocr.CachedInputTokens != nil || ocr.EnergyJoules != nil || ocr.EstimatedCostUSD != nil {
			return errors.New("deepseek ocr must omit neuralwatt fields")
		}
	case OCRProviderNameNeuralwatt:
		if ocr.Model != OCRModelDeepSeekV41FlashFlex {
			return errors.New("neuralwatt ocr model invalid")
		}
		if ocr.ServiceTier != OCRServiceTierFlex10 && ocr.ServiceTier != OCRServiceTierFlex35 {
			return errors.New("neuralwatt ocr service_tier invalid")
		}
		if ocr.CachedInputTokens == nil || *ocr.CachedInputTokens < 0 || *ocr.CachedInputTokens > ocr.InputTokens {
			return errors.New("neuralwatt cached_input_tokens invalid")
		}
		if ocr.SucceededPages > ocr.Attempts || ocr.Attempts > 3*ocr.SucceededPages {
			return errors.New("neuralwatt attempts inconsistent with succeeded_pages")
		}
		if ocr.EstimatedCostUSD == nil || !validateFiniteNumber(*ocr.EstimatedCostUSD) || *ocr.EstimatedCostUSD < 0 || *ocr.EstimatedCostUSD > 1_000_000 {
			return errors.New("neuralwatt estimated_cost_usd invalid")
		}
		if ocr.EnergyJoules != nil && (!validateFiniteNumber(*ocr.EnergyJoules) || *ocr.EnergyJoules < 0 || *ocr.EnergyJoules > 1_000_000) {
			return errors.New("neuralwatt energy_joules invalid")
		}
	default:
		return errors.New("ocr provider is unknown")
	}
	return nil
}

type OCRLedgerReserve struct {
	JobID             uuid.UUID
	VersionID         uuid.UUID
	PageIndex         int
	Provider          string
	Model             string
	ServiceTier       string
	ReservedCostUSD   int64 // 10-decimal scaled units
	MonthlyCostCapUSD string
	At                time.Time
}

type OCRLedgerReservation struct {
	AttemptID uuid.UUID
}

type OCRLedgerFinalize struct {
	AttemptID         uuid.UUID
	State             string // finalized | uncertain
	Outcome           string
	InputTokens       int64
	OutputTokens      int64
	CachedInputTokens int64
	EnergyJoules      *float64
	EstimatedCostUSD  int64
	ReservedCostUSD   int64
	CostBasis         string
	TierMismatch      bool
	ResolvedModel     string
	At                time.Time
}

type OCRLedgerAudit struct {
	JobID       uuid.UUID
	VersionID   uuid.UUID
	PageIndex   int
	Provider    string
	Model       string
	ServiceTier string
	At          time.Time
}

// OCRLedger records one row per provider attempt plus one non-attempt audit
// row (state=finalized, outcome=cost_limit, estimated_cost_usd=0) for
// pre-provider cost-limit blocks. Implementations must enforce the monthly cap
// under a transaction/advisory lock and never edit or delete existing rows.
type OCRLedger interface {
	ReserveAttempt(context.Context, OCRLedgerReserve) (OCRLedgerReservation, error)
	FinalizeAttempt(context.Context, OCRLedgerFinalize) error
	RecordCostLimit(context.Context, OCRLedgerAudit) error
}

// OCRMetricsSink is the additive fixed-label NeuralWatt metrics surface. Costs
// are passed as exact 1e-10 USD units and converted to float64 only at scrape.
type OCRMetricsSink interface {
	RecordTokens(input, cached, output int64)
	RecordEnergy(joules float64)
	RecordEstimatedCost(usdUnits int64)
	RecordUncertain(usdUnits int64)
	RecordTierMismatch()
	SetCostCapUSD(usd string)
	SetCostCapExceeded(exceeded bool)
}

type ocrJobScope struct {
	JobID     uuid.UUID
	VersionID uuid.UUID
}

type ocrJobScopeKey struct{}

func withOCRJobScope(ctx context.Context, jobID, versionID uuid.UUID) context.Context {
	return context.WithValue(ctx, ocrJobScopeKey{}, ocrJobScope{JobID: jobID, VersionID: versionID})
}

func ocrJobScopeFromContext(ctx context.Context) ocrJobScope {
	scope, _ := ctx.Value(ocrJobScopeKey{}).(ocrJobScope)
	return scope
}
