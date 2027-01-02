package knowledge

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const ocrCostLedgerAdvisoryLock int64 = 6438291182065750100

// PostgresOCRLedger is the transactional, metadata-only cost ledger backed by
// migration 000018. It serializes reservation checks with a transaction-scoped
// advisory lock and never updates or deletes terminal rows.
type PostgresOCRLedger struct {
	db  *gorm.DB
	now func() time.Time
}

var _ OCRLedger = (*PostgresOCRLedger)(nil)

func NewPostgresOCRLedger(db *gorm.DB) *PostgresOCRLedger {
	return &PostgresOCRLedger{db: db, now: func() time.Time { return time.Now().UTC() }}
}

func nullableUUID(id uuid.UUID) any {
	if id == uuid.Nil {
		return nil
	}
	return id
}

func ocrLedgerTime(value time.Time, fallback func() time.Time) time.Time {
	if !value.IsZero() {
		return value.UTC()
	}
	return fallback().UTC()
}

func parseUSDUnitsRat(raw string) (*big.Rat, error) {
	rat, ok := new(big.Rat).SetString(strings.TrimSpace(raw))
	if !ok || rat.Sign() < 0 {
		return nil, fmt.Errorf("invalid cost decimal %q", raw)
	}
	return rat, nil
}

func (l *PostgresOCRLedger) ReserveAttempt(ctx context.Context, reserve OCRLedgerReserve) (OCRLedgerReservation, error) {
	if l == nil || l.db == nil {
		return OCRLedgerReservation{}, errors.New("ocr cost ledger unavailable")
	}
	if reserve.ReservedCostUSD <= 0 || reserve.ReservedCostUSD > ocrMaxLedgerUSD {
		return OCRLedgerReservation{}, errors.New("ocr cost reservation out of range")
	}
	if reserve.Provider != OCRProviderNameDeepSeek && reserve.Provider != OCRProviderNameNeuralwatt {
		return OCRLedgerReservation{}, errors.New("ocr ledger provider invalid")
	}
	capValue, err := parseUSDUnitsRat(reserve.MonthlyCostCapUSD)
	if err != nil || capValue.Sign() <= 0 {
		return OCRLedgerReservation{}, errors.New("ocr monthly cost cap invalid")
	}
	reservationValue := new(big.Rat).SetFrac(big.NewInt(reserve.ReservedCostUSD), big.NewInt(ocrCostScale))
	at := ocrLedgerTime(reserve.At, l.now)
	// The monthly cap covers the UTC calendar month containing the attempt
	// timestamp (reserve.At when set, otherwise the ledger clock), using the
	// half-open range [month_start_utc, next_month_start_utc) on created_at so
	// the (created_at, state) index stays usable. Within that period finalized
	// rows count estimated_cost_usd and reserved/uncertain rows count
	// reserved_cost_usd in their original created_at month even if they are
	// finalized in a later month. This UTC calendar-month boundary remains
	// subject to owner/Rig confirmation before Gate 6 activation.
	monthStart := time.Date(at.Year(), at.Month(), 1, 0, 0, 0, 0, time.UTC)
	nextMonthStart := monthStart.AddDate(0, 1, 0)
	var attemptID uuid.UUID
	err = l.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`SELECT pg_advisory_xact_lock(?)`, ocrCostLedgerAdvisoryLock).Error; err != nil {
			return fmt.Errorf("lock ocr cost ledger: %w", err)
		}
		var usedText string
		if err := tx.Raw(`
			SELECT COALESCE(SUM(
				CASE state
					WHEN 'finalized' THEN estimated_cost_usd
					WHEN 'reserved' THEN reserved_cost_usd
					WHEN 'uncertain' THEN reserved_cost_usd
					ELSE 0
				END
			), 0)::text
			FROM knowledge_ocr_cost_ledger
			WHERE created_at >= ? AND created_at < ?`,
			monthStart, nextMonthStart).Scan(&usedText).Error; err != nil {
			return fmt.Errorf("sum ocr cost ledger: %w", err)
		}
		usedValue, err := parseUSDUnitsRat(usedText)
		if err != nil {
			return fmt.Errorf("parse ocr cost ledger sum: %w", err)
		}
		total := new(big.Rat).Add(usedValue, reservationValue)
		if total.Cmp(capValue) > 0 {
			return errors.New("ocr monthly cost cap exceeded")
		}
		attemptID = uuid.New()
		if err := tx.Exec(`
			INSERT INTO knowledge_ocr_cost_ledger
				(attempt_id, job_id, version_id, page_index, provider, model, service_tier,
				 state, outcome, reserved_cost_usd, estimated_cost_usd, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, 'reserved', '', ?::numeric, 0::numeric, ?)`,
			attemptID, nullableUUID(reserve.JobID), nullableUUID(reserve.VersionID), reserve.PageIndex,
			reserve.Provider, reserve.Model, reserve.ServiceTier,
			formatOCRCostUnits(reserve.ReservedCostUSD), at).Error; err != nil {
			return fmt.Errorf("insert ocr cost reservation: %w", err)
		}
		return nil
	})
	if err != nil {
		return OCRLedgerReservation{}, err
	}
	return OCRLedgerReservation{AttemptID: attemptID}, nil
}

func (l *PostgresOCRLedger) FinalizeAttempt(ctx context.Context, finalize OCRLedgerFinalize) error {
	if l == nil || l.db == nil {
		return errors.New("ocr cost ledger unavailable")
	}
	if finalize.AttemptID == uuid.Nil {
		return errors.New("ocr ledger attempt id is required")
	}
	if finalize.State != "finalized" && finalize.State != "uncertain" {
		return errors.New("ocr ledger final state must be finalized or uncertain")
	}
	estimated := finalize.EstimatedCostUSD
	reserved := finalize.ReservedCostUSD
	if estimated < 0 || reserved < 0 || estimated > ocrMaxLedgerUSD || reserved > ocrMaxLedgerUSD {
		return errors.New("ocr ledger cost out of range")
	}
	if finalize.State == "uncertain" && estimated == 0 && reserved > 0 {
		estimated = reserved
	}
	var energy any
	if finalize.EnergyJoules != nil {
		energy = strconv.FormatFloat(*finalize.EnergyJoules, 'f', -1, 64)
	}
	at := ocrLedgerTime(finalize.At, l.now)
	return l.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Exec(`
			UPDATE knowledge_ocr_cost_ledger
			SET state = ?, outcome = ?, input_tokens = ?, output_tokens = ?, cached_input_tokens = ?,
				energy_joules = ?::numeric, estimated_cost_usd = ?::numeric, cost_basis = ?,
				tier_mismatch = ?, resolved_model = ?, finalized_at = ?
			WHERE attempt_id = ? AND state = 'reserved'`,
			finalize.State, finalize.Outcome, finalize.InputTokens, finalize.OutputTokens, finalize.CachedInputTokens,
			energy, formatOCRCostUnits(estimated), finalize.CostBasis, finalize.TierMismatch,
			finalize.ResolvedModel, at, finalize.AttemptID)
		if result.Error != nil {
			return fmt.Errorf("finalize ocr cost attempt: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return errors.New("ocr cost attempt is not reserved")
		}
		return nil
	})
}

func (l *PostgresOCRLedger) RecordCostLimit(ctx context.Context, audit OCRLedgerAudit) error {
	if l == nil || l.db == nil {
		return errors.New("ocr cost ledger unavailable")
	}
	if audit.Provider != OCRProviderNameDeepSeek && audit.Provider != OCRProviderNameNeuralwatt {
		return errors.New("ocr ledger provider invalid")
	}
	at := ocrLedgerTime(audit.At, l.now)
	attemptID := uuid.New()
	return l.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`
			INSERT INTO knowledge_ocr_cost_ledger
				(attempt_id, job_id, version_id, page_index, provider, model, service_tier,
				 state, outcome, reserved_cost_usd, estimated_cost_usd, cost_basis, created_at, finalized_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, 'finalized', 'cost_limit', 0::numeric, 0::numeric, 'cost_limit', ?, ?)`,
			attemptID, nullableUUID(audit.JobID), nullableUUID(audit.VersionID), audit.PageIndex,
			audit.Provider, audit.Model, audit.ServiceTier, at, at).Error; err != nil {
			return fmt.Errorf("record ocr cost limit audit: %w", err)
		}
		return nil
	})
}
