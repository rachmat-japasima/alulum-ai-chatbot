package knowledge

import (
	"context"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
)

func TestKnowledgeOCRLedgerMigration000018UpAndDown(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	client := setupMediaMigrationSchema(t, databaseURL, 17)
	var tableCount int
	if err := client.DB.Raw(`SELECT count(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = 'knowledge_ocr_cost_ledger'`).Scan(&tableCount).Error; err != nil || tableCount != 0 {
		t.Fatalf("ledger table before migration 18 = %d err=%v", tableCount, err)
	}

	applyKnowledgeMigration(t, client.SQL, 18, "up")
	if err := client.DB.Raw(`SELECT count(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = 'knowledge_ocr_cost_ledger'`).Scan(&tableCount).Error; err != nil || tableCount != 1 {
		t.Fatalf("ledger table after migration 18 = %d err=%v", tableCount, err)
	}

	rows, err := client.SQL.QueryContext(context.Background(), `
		SELECT column_name FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'knowledge_ocr_cost_ledger'
		ORDER BY ordinal_position`)
	if err != nil {
		t.Fatal(err)
	}
	var columns []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		columns = append(columns, name)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	expected := []string{
		"id", "attempt_id", "job_id", "version_id", "page_index", "provider", "model", "service_tier",
		"state", "outcome", "input_tokens", "output_tokens", "cached_input_tokens", "energy_joules",
		"reserved_cost_usd", "estimated_cost_usd", "cost_basis", "tier_mismatch", "resolved_model",
		"created_at", "finalized_at",
	}
	if len(columns) != len(expected) {
		t.Fatalf("ledger columns = %v, want %v", columns, expected)
	}
	for i, name := range expected {
		if columns[i] != name {
			t.Fatalf("ledger column[%d] = %q, want %q (all=%v)", i, columns[i], name, columns)
		}
	}
	for _, forbidden := range []string{"content", "text", "filename", "prompt", "response", "body", "secret"} {
		for _, column := range columns {
			if strings.Contains(column, forbidden) {
				t.Fatalf("ledger contains content-like column %q", column)
			}
		}
	}

	// Numeric(18,10) money columns reject negative values and preserve scale.
	attemptID := uuid.New()
	if err := client.DB.Exec(`INSERT INTO knowledge_ocr_cost_ledger (attempt_id, provider, state, reserved_cost_usd) VALUES (?, 'neuralwatt', 'reserved', 0.0001189500)`, attemptID).Error; err != nil {
		t.Fatal(err)
	}
	if err := client.DB.Exec(`INSERT INTO knowledge_ocr_cost_ledger (attempt_id, provider, state, reserved_cost_usd) VALUES (?, 'neuralwatt', 'reserved', -0.0000000001)`, uuid.New()).Error; err == nil {
		t.Fatal("negative reserved cost accepted")
	}
	if err := client.DB.Exec(`INSERT INTO knowledge_ocr_cost_ledger (attempt_id, provider, state) VALUES (?, 'future-v9', 'reserved')`, uuid.New()).Error; err == nil {
		t.Fatal("unknown provider accepted by ledger schema")
	}
	if err := client.DB.Exec(`INSERT INTO knowledge_ocr_cost_ledger (attempt_id, provider, state, outcome) VALUES (?, 'neuralwatt', 'bogus', 'x')`, uuid.New()).Error; err == nil {
		t.Fatal("unknown state accepted by ledger schema")
	}

	// Down migration fails closed while any rows exist.
	if err := applyKnowledgeMigrationResult(client.SQL, 18, "down"); err == nil || !strings.Contains(err.Error(), "rows exist") {
		t.Fatalf("down with rows err = %v", err)
	}
	if err := client.DB.Raw(`SELECT count(*) FROM knowledge_ocr_cost_ledger`).Scan(&tableCount).Error; err != nil || tableCount != 1 {
		t.Fatalf("row lost after failed down migration: %d err=%v", tableCount, err)
	}
	if err := client.DB.Exec(`DELETE FROM knowledge_ocr_cost_ledger`).Error; err != nil {
		t.Fatal(err)
	}
	applyKnowledgeMigration(t, client.SQL, 18, "down")
	if err := client.DB.Raw(`SELECT count(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = 'knowledge_ocr_cost_ledger'`).Scan(&tableCount).Error; err != nil || tableCount != 0 {
		t.Fatalf("ledger table after down = %d err=%v", tableCount, err)
	}
	applyKnowledgeMigration(t, client.SQL, 18, "up")
	if err := client.DB.Raw(`SELECT count(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = 'knowledge_ocr_cost_ledger'`).Scan(&tableCount).Error; err != nil || tableCount != 1 {
		t.Fatalf("ledger table after re-up = %d err=%v", tableCount, err)
	}
}

type ocrLedgerRowSnapshot struct {
	AttemptID         uuid.UUID
	JobID             *uuid.UUID
	VersionID         *uuid.UUID
	PageIndex         int
	Provider          string
	Model             string
	ServiceTier       string
	State             string
	Outcome           string
	InputTokens       int64
	OutputTokens      int64
	CachedInputTokens int64
	EnergyJoules      *float64
	ReservedCost      string
	EstimatedCost     string
	CostBasis         string
	TierMismatch      bool
	ResolvedModel     string
	CreatedAt         time.Time
	FinalizedAt       *time.Time
}

func readOCRLedgerRows(t *testing.T, client *database.Client) []ocrLedgerRowSnapshot {
	t.Helper()
	var rows []ocrLedgerRowSnapshot
	if err := client.DB.Raw(`
		SELECT attempt_id, job_id, version_id, page_index, provider, model, service_tier,
			state, outcome, input_tokens, output_tokens, cached_input_tokens,
			energy_joules::double precision, reserved_cost_usd::text AS reserved_cost, estimated_cost_usd::text AS estimated_cost,
			cost_basis, tier_mismatch, resolved_model, created_at, finalized_at
		FROM knowledge_ocr_cost_ledger ORDER BY id`).Scan(&rows).Error; err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestPostgresOCRLedgerReserveFinalizeAudit(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	client := setupMediaMigrationSchema(t, databaseURL, 18)
	ledger := NewPostgresOCRLedger(client.DB)
	ctx := context.Background()
	jobID, versionID := uuid.New(), uuid.New()
	createdAt := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	finalizedAt := createdAt.Add(2 * time.Second)

	// Constructor/argument validation fails closed.
	var nilLedger *PostgresOCRLedger
	if _, err := nilLedger.ReserveAttempt(ctx, OCRLedgerReserve{}); err == nil {
		t.Fatal("nil ledger reserve accepted")
	}
	if err := nilLedger.FinalizeAttempt(ctx, OCRLedgerFinalize{}); err == nil {
		t.Fatal("nil ledger finalize accepted")
	}
	if err := nilLedger.RecordCostLimit(ctx, OCRLedgerAudit{}); err == nil {
		t.Fatal("nil ledger audit accepted")
	}
	if _, err := ledger.ReserveAttempt(ctx, OCRLedgerReserve{
		Provider: OCRProviderNameNeuralwatt, ReservedCostUSD: 0, MonthlyCostCapUSD: "100",
	}); err == nil {
		t.Fatal("zero reservation accepted")
	}
	if _, err := ledger.ReserveAttempt(ctx, OCRLedgerReserve{
		Provider: OCRProviderNameNeuralwatt, ReservedCostUSD: 1000, MonthlyCostCapUSD: "0",
	}); err == nil {
		t.Fatal("zero cap accepted")
	}
	if _, err := ledger.ReserveAttempt(ctx, OCRLedgerReserve{
		Provider: "future-v9", ReservedCostUSD: 1000, MonthlyCostCapUSD: "100",
	}); err == nil {
		t.Fatal("unknown provider accepted")
	}

	reservation, err := ledger.ReserveAttempt(ctx, OCRLedgerReserve{
		JobID: jobID, VersionID: versionID, PageIndex: 2,
		Provider: OCRProviderNameNeuralwatt,
		Model:    OCRModelDeepSeekV41FlashFlex, ServiceTier: OCRServiceTierFlex35,
		ReservedCostUSD: 1_189_500, MonthlyCostCapUSD: "100.0000000000", At: createdAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	if reservation.AttemptID == uuid.Nil {
		t.Fatal("reservation attempt id is nil")
	}
	rows := readOCRLedgerRows(t, client)
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	row := rows[0]
	if row.AttemptID != reservation.AttemptID || row.JobID == nil || *row.JobID != jobID ||
		row.VersionID == nil || *row.VersionID != versionID || row.PageIndex != 2 ||
		row.Provider != OCRProviderNameNeuralwatt || row.Model != OCRModelDeepSeekV41FlashFlex ||
		row.ServiceTier != OCRServiceTierFlex35 || row.State != "reserved" || row.Outcome != "" ||
		row.ReservedCost != "0.0001189500" || row.EstimatedCost != "0.0000000000" ||
		row.CostBasis != "" || row.TierMismatch || !row.CreatedAt.Equal(createdAt) || row.FinalizedAt != nil {
		t.Fatalf("reserved row = %+v", row)
	}

	energy := 300.0
	finalize := OCRLedgerFinalize{
		AttemptID: reservation.AttemptID, State: "finalized", Outcome: "success",
		InputTokens: 1000, OutputTokens: 100, CachedInputTokens: 200, EnergyJoules: &energy,
		EstimatedCostUSD: 1_189_500, ReservedCostUSD: 1_189_500, CostBasis: "token_ceiling",
		ResolvedModel: OCRModelDeepSeekV41FlashFlex, At: finalizedAt,
	}
	if err := ledger.FinalizeAttempt(ctx, finalize); err != nil {
		t.Fatal(err)
	}
	row = readOCRLedgerRows(t, client)[0]
	if row.State != "finalized" || row.Outcome != "success" || row.InputTokens != 1000 ||
		row.OutputTokens != 100 || row.CachedInputTokens != 200 || row.EnergyJoules == nil || *row.EnergyJoules != 300 ||
		row.EstimatedCost != "0.0001189500" || row.CostBasis != "token_ceiling" ||
		row.TierMismatch || row.ResolvedModel != OCRModelDeepSeekV41FlashFlex ||
		row.FinalizedAt == nil || !row.FinalizedAt.Equal(finalizedAt) {
		t.Fatalf("finalized row = %+v", row)
	}
	// Terminal rows are immutable: second finalize and edits fail closed.
	if err := ledger.FinalizeAttempt(ctx, finalize); err == nil {
		t.Fatal("finalized row finalized twice")
	}

	// Uncertain attempts without an explicit estimate default to the reservation.
	uncertainRes, err := ledger.ReserveAttempt(ctx, OCRLedgerReserve{
		JobID: jobID, VersionID: versionID, PageIndex: 3,
		Provider: OCRProviderNameNeuralwatt, Model: OCRModelDeepSeekV41FlashFlex, ServiceTier: OCRServiceTierFlex35,
		ReservedCostUSD: 500_000_000, MonthlyCostCapUSD: "100", At: createdAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ledger.FinalizeAttempt(ctx, OCRLedgerFinalize{
		AttemptID: uncertainRes.AttemptID, State: "uncertain", Outcome: "timeout",
		ReservedCostUSD: 500_000_000, CostBasis: "uncertain_reservation", At: finalizedAt,
	}); err != nil {
		t.Fatal(err)
	}
	if err := ledger.FinalizeAttempt(ctx, OCRLedgerFinalize{
		AttemptID: uuid.New(), State: "finalized", Outcome: "success",
	}); err == nil {
		t.Fatal("unknown attempt finalized")
	}
	if err := ledger.FinalizeAttempt(ctx, OCRLedgerFinalize{
		AttemptID: uncertainRes.AttemptID, State: "reserved", Outcome: "success",
	}); err == nil {
		t.Fatal("invalid final state accepted")
	}

	auditAt := createdAt.Add(3 * time.Second)
	if err := ledger.RecordCostLimit(ctx, OCRLedgerAudit{
		JobID: jobID, VersionID: versionID, PageIndex: 4,
		Provider: OCRProviderNameNeuralwatt, Model: OCRModelDeepSeekV41FlashFlex,
		ServiceTier: OCRServiceTierFlex35, At: auditAt,
	}); err != nil {
		t.Fatal(err)
	}
	if err := ledger.RecordCostLimit(ctx, OCRLedgerAudit{Provider: "future-v9"}); err == nil {
		t.Fatal("audit accepted unknown provider")
	}

	rows = readOCRLedgerRows(t, client)
	if len(rows) != 3 {
		t.Fatalf("rows after audit = %+v", rows)
	}
	uncertainRow := rows[1]
	if uncertainRow.AttemptID != uncertainRes.AttemptID || uncertainRow.State != "uncertain" ||
		uncertainRow.Outcome != "timeout" || uncertainRow.ReservedCost != "0.0500000000" ||
		uncertainRow.EstimatedCost != "0.0500000000" || uncertainRow.CostBasis != "uncertain_reservation" {
		t.Fatalf("uncertain row = %+v", uncertainRow)
	}
	auditRow := rows[2]
	if auditRow.State != "finalized" || auditRow.Outcome != "cost_limit" ||
		auditRow.ReservedCost != "0.0000000000" || auditRow.EstimatedCost != "0.0000000000" ||
		auditRow.CostBasis != "cost_limit" || auditRow.PageIndex != 4 ||
		!auditRow.CreatedAt.Equal(auditAt) || auditRow.FinalizedAt == nil || !auditRow.FinalizedAt.Equal(auditAt) ||
		auditRow.JobID == nil || *auditRow.JobID != jobID || auditRow.VersionID == nil || *auditRow.VersionID != versionID {
		t.Fatalf("cost limit audit row = %+v", auditRow)
	}
	// The audit row is excluded from provider-attempt rows.
	var attemptRows int
	if err := client.DB.Raw(`SELECT count(*) FROM knowledge_ocr_cost_ledger WHERE outcome <> 'cost_limit'`).Scan(&attemptRows).Error; err != nil || attemptRows != 2 {
		t.Fatalf("attempt rows = %d err=%v", attemptRows, err)
	}
	// All attempt IDs are unique.
	if rows[0].AttemptID == rows[1].AttemptID || rows[0].AttemptID == rows[2].AttemptID || rows[1].AttemptID == rows[2].AttemptID {
		t.Fatalf("duplicate attempt ids in %+v", rows)
	}
}

func TestPostgresOCRLedgerMonthlyCapAccounting(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	client := setupMediaMigrationSchema(t, databaseURL, 18)
	ledger := NewPostgresOCRLedger(client.DB)
	ctx := context.Background()
	jobID, versionID := uuid.New(), uuid.New()
	reserve := func(units int64) (OCRLedgerReservation, error) {
		return ledger.ReserveAttempt(ctx, OCRLedgerReserve{
			JobID: jobID, VersionID: versionID, PageIndex: 1,
			Provider: OCRProviderNameNeuralwatt, Model: OCRModelDeepSeekV41FlashFlex,
			ServiceTier: OCRServiceTierFlex35, ReservedCostUSD: units,
			MonthlyCostCapUSD: "1.0000000000",
		})
	}
	// 0.4 USD reserved out of a 1 USD cap.
	first, err := reserve(4_000_000_000)
	if err != nil {
		t.Fatal(err)
	}
	// Another 0.7 would push the reserved total to 1.1, so it is rejected.
	if _, err := reserve(7_000_000_000); err == nil {
		t.Fatal("reservation exceeding cap accepted")
	}
	// Finalize actual cost 0.1 (less than the 0.4 reservation): usage drops to 0.1.
	if err := ledger.FinalizeAttempt(ctx, OCRLedgerFinalize{
		AttemptID: first.AttemptID, State: "finalized", Outcome: "success",
		ReservedCostUSD: 4_000_000_000, EstimatedCostUSD: 1_000_000_000, CostBasis: "token_ceiling",
	}); err != nil {
		t.Fatal(err)
	}
	// Reserve 0.3, then mark it uncertain: it counts at its 0.3 reservation.
	second, err := reserve(3_000_000_000)
	if err != nil {
		t.Fatal(err)
	}
	if err := ledger.FinalizeAttempt(ctx, OCRLedgerFinalize{
		AttemptID: second.AttemptID, State: "uncertain", Outcome: "timeout",
		ReservedCostUSD: 3_000_000_000, CostBasis: "uncertain_reservation",
	}); err != nil {
		t.Fatal(err)
	}
	// Used = 0.1 + 0.3 = 0.4, so a further 0.6 reservation fits exactly.
	third, err := reserve(6_000_000_000)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reserve(1); err == nil {
		t.Fatal("reservation above exact cap accepted")
	}
	// Actual cost 0.8 above the 0.6 reservation is recorded in full and blocks
	// future calls until owner reconciliation.
	if err := ledger.FinalizeAttempt(ctx, OCRLedgerFinalize{
		AttemptID: third.AttemptID, State: "finalized", Outcome: "success",
		ReservedCostUSD: 6_000_000_000, EstimatedCostUSD: 8_000_000_000, CostBasis: "token_ceiling",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := reserve(1); err == nil {
		t.Fatal("future reservation accepted after actual cost exceeded cap")
	}
	rows := readOCRLedgerRows(t, client)
	if len(rows) != 3 || rows[0].EstimatedCost != "0.1000000000" ||
		rows[1].State != "uncertain" || rows[1].EstimatedCost != "0.3000000000" ||
		rows[2].EstimatedCost != "0.8000000000" {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestPostgresOCRLedgerMonthlyCapScopesToUTCCalendarMonth(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	client := setupMediaMigrationSchema(t, databaseURL, 18)
	ledger := NewPostgresOCRLedger(client.DB)
	ctx := context.Background()
	jobID, versionID := uuid.New(), uuid.New()
	reserveAt := func(at time.Time, units int64) (OCRLedgerReservation, error) {
		return ledger.ReserveAttempt(ctx, OCRLedgerReserve{
			JobID: jobID, VersionID: versionID, PageIndex: 1,
			Provider: OCRProviderNameNeuralwatt, Model: OCRModelDeepSeekV41FlashFlex,
			ServiceTier: OCRServiceTierFlex35, ReservedCostUSD: units,
			MonthlyCostCapUSD: "1.0000000000", At: at,
		})
	}
	december := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)
	januaryBoundary := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	januaryLater := time.Date(2027, 1, 15, 12, 0, 0, 0, time.UTC)
	februaryLater := time.Date(2027, 2, 2, 8, 0, 0, 0, time.UTC)

	// Consume the 1.0 USD cap in December; that row must not block January.
	decemberReservation, err := reserveAt(december, 10_000_000_000)
	if err != nil {
		t.Fatal(err)
	}
	// The exact next-month boundary belongs to the new UTC calendar month.
	januaryReservation, err := reserveAt(januaryBoundary, 6_000_000_000)
	if err != nil {
		t.Fatalf("previous-month cap blocked new month at boundary: %v", err)
	}
	// Same-month spend still enforces the cap: 0.6 + 0.5 > 1.0.
	if _, err := reserveAt(januaryLater, 5_000_000_000); err == nil || !strings.Contains(err.Error(), "exceeded") {
		t.Fatalf("same-month over-cap reservation err = %v", err)
	}
	// Finalizing the December row during January keeps its creation month and
	// must not change January's remaining capacity.
	if err := ledger.FinalizeAttempt(ctx, OCRLedgerFinalize{
		AttemptID: decemberReservation.AttemptID, State: "finalized", Outcome: "success",
		ReservedCostUSD: 10_000_000_000, EstimatedCostUSD: 9_000_000_000,
		CostBasis: "token_ceiling", At: januaryLater.Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	// January has 0.4 left, so 0.4 fits exactly and even 1 unit more is blocked.
	januarySecond, err := reserveAt(januaryLater.Add(2*time.Minute), 4_000_000_000)
	if err != nil {
		t.Fatalf("late December finalization reduced January capacity: %v", err)
	}
	if _, err := reserveAt(januaryLater.Add(3*time.Minute), 1); err == nil || !strings.Contains(err.Error(), "exceeded") {
		t.Fatalf("January reservation above cap err = %v", err)
	}
	// Finalizing a January row during February must still count in January, not
	// February. February starts empty and also exercises the ledger-now fallback.
	ledger.now = func() time.Time { return februaryLater }
	if err := ledger.FinalizeAttempt(ctx, OCRLedgerFinalize{
		AttemptID: januaryReservation.AttemptID, State: "finalized", Outcome: "success",
		ReservedCostUSD: 6_000_000_000, EstimatedCostUSD: 8_000_000_000,
		CostBasis: "token_ceiling", At: februaryLater.Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	februaryFirst, err := reserveAt(time.Time{}, 5_000_000_000)
	if err != nil {
		t.Fatalf("late January finalization reduced February capacity: %v", err)
	}
	februarySecond, err := reserveAt(time.Time{}, 5_000_000_000)
	if err != nil {
		t.Fatalf("February cap accounting rejected exact limit: %v", err)
	}
	if _, err := reserveAt(time.Time{}, 1); err == nil || !strings.Contains(err.Error(), "exceeded") {
		t.Fatalf("February reservation above cap err = %v", err)
	}

	rows := readOCRLedgerRows(t, client)
	if len(rows) != 5 {
		t.Fatalf("rows = %d, want 5", len(rows))
	}
	if rows[0].AttemptID != decemberReservation.AttemptID || rows[0].State != "finalized" ||
		!rows[0].CreatedAt.Equal(december) || rows[0].FinalizedAt == nil ||
		!rows[0].FinalizedAt.Equal(januaryLater.Add(time.Minute)) {
		t.Fatalf("december row = %+v", rows[0])
	}
	if rows[1].AttemptID != januaryReservation.AttemptID || rows[1].State != "finalized" ||
		!rows[1].CreatedAt.Equal(januaryBoundary) || rows[1].FinalizedAt == nil ||
		!rows[1].FinalizedAt.Equal(februaryLater.Add(time.Minute)) {
		t.Fatalf("january finalized row = %+v", rows[1])
	}
	if rows[2].AttemptID != januarySecond.AttemptID || rows[2].State != "reserved" ||
		!rows[2].CreatedAt.Equal(januaryLater.Add(2*time.Minute)) {
		t.Fatalf("january reserved row = %+v", rows[2])
	}
	if rows[3].AttemptID != februaryFirst.AttemptID || rows[3].State != "reserved" ||
		!rows[3].CreatedAt.Equal(februaryLater) {
		t.Fatalf("february first row = %+v", rows[3])
	}
	if rows[4].AttemptID != februarySecond.AttemptID || rows[4].State != "reserved" ||
		!rows[4].CreatedAt.Equal(februaryLater) {
		t.Fatalf("february second row = %+v", rows[4])
	}
}

func openClientWithSearchPath(t *testing.T, databaseURL, schema string) *database.Client {
	t.Helper()
	separator := "?"
	if strings.Contains(databaseURL, "?") {
		separator = "&"
	}
	options, err := url.ParseQuery("options=-csearch_path=" + schema + ",public")
	if err != nil {
		t.Fatal(err)
	}
	dsn := databaseURL + separator + "options=" + url.QueryEscape(options.Get("options"))
	client, err := database.Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	client.SQL.SetMaxOpenConns(8)
	client.SQL.SetMaxIdleConns(8)
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestPostgresOCRLedgerConcurrentCapReservations(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	client := setupMediaMigrationSchema(t, databaseURL, 18)
	var schema string
	if err := client.DB.Raw(`SELECT current_schema()`).Scan(&schema).Error; err != nil || schema == "" {
		t.Fatalf("schema = %q err=%v", schema, err)
	}
	concurrent := openClientWithSearchPath(t, databaseURL, schema)
	ledger := NewPostgresOCRLedger(concurrent.DB)

	const workers = 8
	// Cap 1.0 USD; each reservation is 0.2 USD, so exactly 5 may succeed.
	start := make(chan struct{})
	var wg sync.WaitGroup
	var success atomic.Int32
	var capFailures atomic.Int32
	var otherFailures atomic.Int32
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := ledger.ReserveAttempt(context.Background(), OCRLedgerReserve{
				JobID: uuid.New(), VersionID: uuid.New(), PageIndex: 1,
				Provider: OCRProviderNameNeuralwatt, Model: OCRModelDeepSeekV41FlashFlex,
				ServiceTier: OCRServiceTierFlex35, ReservedCostUSD: 2_000_000_000,
				MonthlyCostCapUSD: "1",
			})
			if err == nil {
				success.Add(1)
				return
			}
			if strings.Contains(err.Error(), "exceeded") {
				capFailures.Add(1)
				return
			}
			otherFailures.Add(1)
			t.Logf("unexpected reserve error: %v", err)
		}()
	}
	close(start)
	wg.Wait()
	if success.Load() != 5 || capFailures.Load() != 3 || otherFailures.Load() != 0 {
		t.Fatalf("success=%d capFailures=%d other=%d", success.Load(), capFailures.Load(), otherFailures.Load())
	}
	var rows int
	if err := client.DB.Raw(`SELECT count(*) FROM knowledge_ocr_cost_ledger WHERE state = 'reserved'`).Scan(&rows).Error; err != nil || rows != 5 {
		t.Fatalf("reserved rows = %d err=%v", rows, err)
	}
}

func TestKnowledgeNeuralwattM5FailedJobAndReprocessRecovery(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	fixture := newMediaDBFixtureAt(t, databaseURL, 18)
	ledger := NewPostgresOCRLedger(fixture.client.DB)
	ctx := fixture.ctx
	data := makeTestPNG(t, 2, 2)
	created := fixture.createMediaDocument(t, "neuralwatt-m5", "scan.png", "image/png", data)
	versionID, documentID := created.Version.ID, created.Document.ID

	leases, err := fixture.service.ClaimJobs(ctx, ClaimJobsInput{
		LeaseOwner: "ocr-worker-m5", Kind: JobKindOCR, Limit: 10, LeaseFor: time.Minute, Now: time.Now().UTC(),
	})
	if err != nil || len(leases) != 1 {
		t.Fatalf("initial claim = %+v err=%v", leases, err)
	}
	oldLease := leases[0]
	if oldLease.VersionID != versionID || oldLease.JobID == uuid.Nil {
		t.Fatalf("lease = %+v", oldLease)
	}
	auditAt := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := ledger.RecordCostLimit(ctx, OCRLedgerAudit{
		JobID: oldLease.JobID, VersionID: versionID, PageIndex: 1,
		Provider: OCRProviderNameNeuralwatt, Model: OCRModelDeepSeekV41FlashFlex,
		ServiceTier: OCRServiceTierFlex35, At: auditAt,
	}); err != nil {
		t.Fatal(err)
	}
	// OCR_COST_LIMIT is terminal/non-retryable and fails the version without
	// fabricating a successful OCR metadata aggregate.
	if err := fixture.service.FailExtraction(ctx, ExtractFailureInput{
		JobID: oldLease.JobID, LeaseOwner: oldLease.LeaseOwner, FencingGeneration: oldLease.FencingGeneration,
		FailureCode: FailureOCRCostLimit, Retryable: false, Request: RequestMeta{RequestID: "m5-fail", TraceID: "m5-trace"},
	}); err != nil {
		t.Fatal(err)
	}
	var oldJobState, oldJobCode string
	var oldJobAttempts, oldJobFencing int64
	if err := fixture.client.DB.Raw(`
		SELECT state, COALESCE(last_error_code, ''), attempts, fencing_generation
		FROM knowledge_ingestion_jobs WHERE id = ?`, oldLease.JobID).
		Row().Scan(&oldJobState, &oldJobCode, &oldJobAttempts, &oldJobFencing); err != nil {
		t.Fatal(err)
	}
	if oldJobState != "failed" || oldJobCode != FailureOCRCostLimit {
		t.Fatalf("old job = %s/%s", oldJobState, oldJobCode)
	}
	detail, err := fixture.service.GetVersion(ctx, fixture.actor, documentID, versionID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Status != "failed" || detail.FailureCode == nil || *detail.FailureCode != FailureOCRCostLimit ||
		detail.ExtractionMetadata.OCR != nil {
		t.Fatalf("failed version = %+v metadata=%+v", detail, detail.ExtractionMetadata)
	}
	oldRevision := detail.Revision
	var oldFailedAudit string
	if err := fixture.client.DB.Raw(`
		SELECT metadata::text FROM audit_logs
		WHERE action = 'knowledge.extraction.failed' AND resource_id = ? ORDER BY created_at DESC LIMIT 1`, versionID.String()).
		Scan(&oldFailedAudit).Error; err != nil || !strings.Contains(oldFailedAudit, FailureOCRCostLimit) {
		t.Fatalf("failed audit = %q err=%v", oldFailedAudit, err)
	}
	ledgerRowsBefore := readOCRLedgerRows(t, fixture.client)
	if len(ledgerRowsBefore) != 1 || ledgerRowsBefore[0].Outcome != "cost_limit" {
		t.Fatalf("ledger before reprocess = %+v", ledgerRowsBefore)
	}
	var auditCountBefore int
	if err := fixture.client.DB.Raw(`SELECT count(*) FROM audit_logs WHERE resource_id = ?`, versionID.String()).
		Scan(&auditCountBefore).Error; err != nil {
		t.Fatal(err)
	}

	// Reprocess preconditions: stale expected_revision is rejected with no new
	// job, audit, or ledger mutation.
	if _, err := fixture.service.Reprocess(ctx, ReprocessInput{
		Actor: fixture.actor, Request: RequestMeta{RequestID: "m5-bad-reprocess"},
		DocumentID: documentID, VersionID: versionID, ExpectedRevision: oldRevision + 10,
	}); err == nil {
		t.Fatal("stale expected_revision reprocess accepted")
	}
	var countAfterBad int
	if err := fixture.client.DB.Raw(`SELECT count(*) FROM knowledge_ingestion_jobs WHERE version_id = ?`, versionID).Scan(&countAfterBad).Error; err != nil || countAfterBad != 1 {
		t.Fatalf("jobs after rejected reprocess = %d err=%v", countAfterBad, err)
	}

	reprocessed, err := fixture.service.Reprocess(ctx, ReprocessInput{
		Actor: fixture.actor, Request: RequestMeta{RequestID: "m5-reprocess", TraceID: "m5-trace"},
		DocumentID: documentID, VersionID: versionID, ExpectedRevision: oldRevision,
	})
	if err != nil {
		t.Fatal(err)
	}
	if reprocessed.Job.ID == uuid.Nil || reprocessed.Job.ID == oldLease.JobID || reprocessed.Job.Kind != JobKindOCR {
		t.Fatalf("reprocessed job = %+v", reprocessed.Job)
	}
	newJobID := reprocessed.Job.ID
	var reprocessAudit string
	if err := fixture.client.DB.Raw(`
		SELECT metadata::text FROM audit_logs
		WHERE action = 'knowledge.version.reprocess' AND resource_id = ? ORDER BY created_at DESC LIMIT 1`, versionID.String()).
		Scan(&reprocessAudit).Error; err != nil || !strings.Contains(reprocessAudit, newJobID.String()) {
		t.Fatalf("reprocess audit = %q err=%v", reprocessAudit, err)
	}

	// The failed job, its failure audit, and its ledger audit row remain
	// byte-for-byte intact after reprocess.
	var afterState, afterCode string
	var afterAttempts, afterFencing int64
	if err := fixture.client.DB.Raw(`
		SELECT state, COALESCE(last_error_code, ''), attempts, fencing_generation
		FROM knowledge_ingestion_jobs WHERE id = ?`, oldLease.JobID).
		Row().Scan(&afterState, &afterCode, &afterAttempts, &afterFencing); err != nil {
		t.Fatal(err)
	}
	if afterState != oldJobState || afterCode != oldJobCode || afterAttempts != oldJobAttempts || afterFencing != oldJobFencing {
		t.Fatalf("old job mutated: %s/%s/%d/%d", afterState, afterCode, afterAttempts, afterFencing)
	}
	var afterFailedAudit string
	if err := fixture.client.DB.Raw(`
		SELECT metadata::text FROM audit_logs
		WHERE action = 'knowledge.extraction.failed' AND resource_id = ? ORDER BY created_at DESC LIMIT 1`, versionID.String()).
		Scan(&afterFailedAudit).Error; err != nil || afterFailedAudit != oldFailedAudit {
		t.Fatalf("old failure audit changed: %q vs %q", afterFailedAudit, oldFailedAudit)
	}

	newLeases, err := fixture.service.ClaimJobs(ctx, ClaimJobsInput{
		LeaseOwner: "ocr-worker-m5", Kind: JobKindOCR, Limit: 10, LeaseFor: time.Minute, Now: time.Now().UTC(),
	})
	if err != nil || len(newLeases) != 1 || newLeases[0].JobID != newJobID {
		t.Fatalf("reprocess claim = %+v err=%v", newLeases, err)
	}
	newLease := newLeases[0]
	if newLease.VersionID != versionID || newLease.JobID == oldLease.JobID {
		t.Fatalf("reprocess lease = %+v old=%+v", newLease, oldLease)
	}

	// A recorded NeuralWatt attempt uses a new unique attempt id and scope; the
	// old ledger audit row is never rewritten.
	attempt, err := ledger.ReserveAttempt(ctx, OCRLedgerReserve{
		JobID: newLease.JobID, VersionID: versionID, PageIndex: 1,
		Provider: OCRProviderNameNeuralwatt, Model: OCRModelDeepSeekV41FlashFlex,
		ServiceTier: OCRServiceTierFlex35, ReservedCostUSD: 1_502_457_600,
		MonthlyCostCapUSD: "100", At: auditAt.Add(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	energy := 120.0
	if err := ledger.FinalizeAttempt(ctx, OCRLedgerFinalize{
		AttemptID: attempt.AttemptID, State: "finalized", Outcome: "success",
		InputTokens: 500, OutputTokens: 50, CachedInputTokens: 0, EnergyJoules: &energy,
		EstimatedCostUSD: 682_500, ReservedCostUSD: 1_502_457_600,
		CostBasis: "token_ceiling", ResolvedModel: OCRModelDeepSeekV41FlashFlex,
		At: auditAt.Add(time.Minute + time.Second),
	}); err != nil {
		t.Fatal(err)
	}
	completed, err := fixture.service.CompleteExtraction(ctx, ExtractSuccessInput{
		JobID: newLease.JobID, LeaseOwner: newLease.LeaseOwner, FencingGeneration: newLease.FencingGeneration,
		Text: "Isi gambar sintetis", Extractor: "png-v1", ExtractorVersion: "1",
		Metadata: ExtractionMetadata{
			Media: &ExtractionMedia{Kind: "image", Format: "png", PageCount: 1, Width: nwInt(2), Height: nwInt(2), OCRPages: 1},
			OCR: &ExtractionOCR{
				Provider: OCRProviderNameNeuralwatt, Purpose: OCRProviderPurpose, Attempts: 1, SucceededPages: 1,
				InputTokens: 500, OutputTokens: 50, Model: OCRModelDeepSeekV41FlashFlex,
				ServiceTier: OCRServiceTierFlex35, CachedInputTokens: nwInt64(0),
				EstimatedCostUSD: nwFloat(0.000068), EnergyJoules: nwFloat(120),
			},
		},
		Request: RequestMeta{RequestID: "m5-complete", TraceID: "m5-trace"},
	})
	if err != nil {
		t.Fatalf("complete reprocessed job: %v", err)
	}
	if completed.Status != "pending_review" || completed.FailureCode != nil {
		t.Fatalf("completed version = %+v", completed)
	}
	rows := readOCRLedgerRows(t, fixture.client)
	if len(rows) != 2 {
		t.Fatalf("ledger rows = %+v", rows)
	}
	if rows[0].Outcome != "cost_limit" || rows[0].EstimatedCost != "0.0000000000" ||
		rows[0].AttemptID == rows[1].AttemptID {
		t.Fatalf("old ledger row mutated or attempt id reused: %+v", rows)
	}
	if rows[1].AttemptID != attempt.AttemptID || rows[1].JobID == nil || *rows[1].JobID != newJobID ||
		rows[1].State != "finalized" || rows[1].Outcome != "success" || rows[1].EstimatedCost != "0.0000682500" {
		t.Fatalf("new ledger row = %+v", rows[1])
	}
	var auditCountAfter int
	if err := fixture.client.DB.Raw(`SELECT count(*) FROM audit_logs WHERE resource_id = ?`, versionID.String()).
		Scan(&auditCountAfter).Error; err != nil || auditCountAfter <= auditCountBefore+1 {
		t.Fatalf("audit count before=%d after=%d err=%v", auditCountBefore, auditCountAfter, err)
	}
}
