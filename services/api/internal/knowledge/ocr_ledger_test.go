package knowledge

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestParseOCRRateCardRejectsInvalidValues(t *testing.T) {
	valid := neuralwattTestRateCard()
	if _, err := parseOCRRateCard(valid); err != nil {
		t.Fatalf("valid card rejected: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*OCRRateCard)
		want   string
	}{
		{"missing input", func(c *OCRRateCard) { c.InputUSDPerMillion = "" }, "INPUT_USD"},
		{"missing cached", func(c *OCRRateCard) { c.CachedInputUSDPerMillion = "" }, "CACHED_INPUT_USD"},
		{"missing output", func(c *OCRRateCard) { c.OutputUSDPerMillion = "" }, "OUTPUT_USD"},
		{"missing energy", func(c *OCRRateCard) { c.EnergyUSDPerKWh = "" }, "ENERGY_USD"},
		{"missing multiplier", func(c *OCRRateCard) { c.FlexMultiplier = "" }, "FLEX_MULTIPLIER"},
		{"missing cap", func(c *OCRRateCard) { c.MonthlyCostCapUSD = "" }, "MONTHLY_COST_CAP_USD"},
		{"missing reservation", func(c *OCRRateCard) { c.PageCostReservationUSD = "" }, "PAGE_COST_RESERVATION_USD"},
		{"negative input", func(c *OCRRateCard) { c.InputUSDPerMillion = "-0.15" }, "INPUT_USD"},
		{"exponent input", func(c *OCRRateCard) { c.InputUSDPerMillion = "1e-1" }, "INPUT_USD"},
		{"negative multiplier", func(c *OCRRateCard) { c.FlexMultiplier = "-0.5" }, "FLEX_MULTIPLIER"},
		{"zero multiplier", func(c *OCRRateCard) { c.FlexMultiplier = "0" }, "FLEX_MULTIPLIER"},
		{"multiplier above one", func(c *OCRRateCard) { c.FlexMultiplier = "1.0001" }, "FLEX_MULTIPLIER"},
		{"exponent multiplier", func(c *OCRRateCard) { c.FlexMultiplier = "6.5e-1" }, "FLEX_MULTIPLIER"},
		{"zero cap", func(c *OCRRateCard) { c.MonthlyCostCapUSD = "0" }, "MONTHLY_COST_CAP_USD"},
		{"zero reservation", func(c *OCRRateCard) { c.PageCostReservationUSD = "0" }, "PAGE_COST_RESERVATION_USD"},
		{"invalid alert", func(c *OCRRateCard) { c.CostAlertUSD = "-1" }, "COST_ALERT_USD"},
		{"exponent alert", func(c *OCRRateCard) { c.CostAlertUSD = "1e2" }, "COST_ALERT_USD"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			card := valid
			tc.mutate(&card)
			if _, err := parseOCRRateCard(card); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want mention of %s", err, tc.want)
			}
		})
	}
	withAlert := valid
	withAlert.CostAlertUSD = "80"
	if _, err := parseOCRRateCard(withAlert); err != nil {
		t.Fatalf("valid alert rejected: %v", err)
	}
}

func TestOCRRateCardExactCostMath(t *testing.T) {
	rates, err := parseOCRRateCard(neuralwattTestRateCard())
	if err != nil {
		t.Fatal(err)
	}

	// Vector A page 2: 800 uncached input + 200 cached + 100 output, flex-35.
	if got, err := roundRatToOCRCost(rates.tokenCeilingRat(1000, 200, 100, true)); err != nil || got != 1_189_500 {
		t.Fatalf("vector A page2 = %d err=%v, want 1189500", got, err)
	}
	// Vector A page 3: 800 input, 0 cached, 80 output.
	if got, err := roundRatToOCRCost(rates.tokenCeilingRat(800, 0, 80, true)); err != nil || got != 1_092_000 {
		t.Fatalf("vector A page3 = %d err=%v, want 1092000", got, err)
	}
	// Unmultiplied standard-rate ceiling for the same usage.
	if got, err := rates.standardWorstCaseForUsage(1000, 200, 100); err != nil || got != 1_830_000 {
		t.Fatalf("standard usage = %d err=%v, want 1830000", got, err)
	}
	// Vector C image: 500 input, 0 cached, 50 output.
	if got, err := roundRatToOCRCost(rates.tokenCeilingRat(500, 0, 50, true)); err != nil || got != 682_500 {
		t.Fatalf("vector C = %d err=%v, want 682500", got, err)
	}
	// Energy 300 J at $10/kWh × 0.65 is above the token ceiling.
	energy300, err := roundRatToOCRCost(rates.energyEstimateRat(300))
	if err != nil || energy300 != 5_416_667 {
		t.Fatalf("energy 300J = %d err=%v, want 5416667", energy300, err)
	}
	// Energy 1 J is below the token ceiling and rounds half-up at 10 decimals.
	energy1, err := roundRatToOCRCost(rates.energyEstimateRat(1))
	if err != nil || energy1 != 18_056 {
		t.Fatalf("energy 1J = %d err=%v, want 18056", energy1, err)
	}
	if rates.energyEstimateRat(0).Sign() != 0 {
		t.Fatalf("zero energy estimate = %v", rates.energyEstimateRat(0))
	}
	// Full-page standard worst case: 10M input tokens + configured output.
	if got, err := rates.reservedCostForPage(DefaultOCRMaxOutputTokens); err != nil || got != 15_024_576_000 {
		t.Fatalf("reservation default output = %d err=%v, want 15024576000", got, err)
	}
	if got, err := rates.standardWorstCaseForPage(DefaultOCRMaxOutputTokens); err != nil || got != 15_024_576_000 {
		t.Fatalf("standard worst = %d err=%v, want 15024576000", got, err)
	}
	if got, err := rates.standardWorstCaseForPage(LimitOCRMaxOutputTokens); err != nil || got != 15_049_152_000 {
		t.Fatalf("standard worst max output = %d err=%v, want 15049152000", got, err)
	}
	// A page reservation larger than the worst-case ceiling wins.
	highReservation := neuralwattTestRateCard()
	highReservation.PageCostReservationUSD = "100"
	high, err := parseOCRRateCard(highReservation)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := high.reservedCostForPage(DefaultOCRMaxOutputTokens); err != nil || got != 1_000_000_000_000 {
		t.Fatalf("high page reservation = %d err=%v, want 1000000000000", got, err)
	}
	// A zero token rate still has a positive reservation floor.
	freeTokens := neuralwattTestRateCard()
	freeTokens.InputUSDPerMillion = "0"
	freeTokens.CachedInputUSDPerMillion = "0"
	freeTokens.OutputUSDPerMillion = "0"
	free, err := parseOCRRateCard(freeTokens)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := free.reservedCostForPage(DefaultOCRMaxOutputTokens); err != nil || got != 1_000_000 {
		t.Fatalf("reservation floor = %d err=%v, want 1000000", got, err)
	}
}

func TestOCRCostRoundingAndFormatting(t *testing.T) {
	if got := formatOCRCostUnits(1_189_500); got != "0.0001189500" {
		t.Fatalf("format = %q", got)
	}
	if got := formatOCRCostUnits(0); got != "0.0000000000" {
		t.Fatalf("zero format = %q", got)
	}
	// Vector A sum rounds half-up once to 6 decimals: 0.00022815 -> 0.000228.
	if got := ocrCostFloat64FromUnits(2_281_500); got != 0.000228 {
		t.Fatalf("sum rounded = %v, want 0.000228", got)
	}
	// Exact half at the 7th decimal rounds away from zero (HALF_UP).
	if got := ocrCostFloat64FromUnits(15_000); got != 0.000002 {
		t.Fatalf("half-up = %v, want 0.000002", got)
	}
	if got := ocrCostFloat64FromUnits(2_285_000); got != 0.000229 {
		t.Fatalf("half-up sum = %v, want 0.000229", got)
	}
	if got := ocrCostFloat64FromUnits(0); got != 0 {
		t.Fatalf("zero = %v", got)
	}
	if got := ocrCostFloat64FromUnits(-1); got != 0 {
		t.Fatalf("negative = %v", got)
	}
	if got := ocrCostFloat64FromUnits(1_500_000_000); got != 0.15 {
		t.Fatalf("0.15 = %v", got)
	}
}

func TestValidateExtractionOCRBoundaryAcceptance(t *testing.T) {
	// Token/energy/cost upper bounds and attempt ratios are inclusive.
	ocr := &ExtractionOCR{
		Provider: OCRProviderNameNeuralwatt, Purpose: OCRProviderPurpose,
		Attempts: 150, SucceededPages: 50, InputTokens: 500_000_000, OutputTokens: 500_000_000,
		Model: OCRModelDeepSeekV41FlashFlex, ServiceTier: OCRServiceTierFlex10,
		CachedInputTokens: nwInt64(500_000_000), EstimatedCostUSD: nwFloat(1_000_000),
		EnergyJoules: nwFloat(1_000_000),
	}
	if err := ValidateExtractionOCR(ocr); err != nil {
		t.Fatalf("boundary NeuralWatt rejected: %v", err)
	}
	ocr.Attempts = 1
	ocr.SucceededPages = 1
	ocr.InputTokens = 0
	ocr.OutputTokens = 0
	ocr.CachedInputTokens = nwInt64(0)
	ocr.EstimatedCostUSD = nwFloat(0)
	ocr.EnergyJoules = nwFloat(0)
	if err := ValidateExtractionOCR(ocr); err != nil {
		t.Fatalf("zero-usage NeuralWatt rejected: %v", err)
	}
	if math.IsNaN(float64(*ocr.EnergyJoules)) {
		t.Fatal("unreachable")
	}
}

func TestOCRJobScopeContextRoundTrip(t *testing.T) {
	jobID, versionID := uuid.New(), uuid.New()
	ctx := withOCRJobScope(context.Background(), jobID, versionID)
	scope := ocrJobScopeFromContext(ctx)
	if scope.JobID != jobID || scope.VersionID != versionID {
		t.Fatalf("scope = %+v, want job=%s version=%s", scope, jobID, versionID)
	}
	empty := ocrJobScopeFromContext(context.Background())
	if empty.JobID != uuid.Nil || empty.VersionID != uuid.Nil {
		t.Fatalf("empty scope = %+v", empty)
	}
	if d := ocrLedgerTime(time.Time{}, func() time.Time { return time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC) }); d != time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC) {
		t.Fatalf("fallback time = %v", d)
	}
	if d := ocrLedgerTime(time.Date(2020, 1, 1, 0, 0, 0, 0, time.FixedZone("x", 3600)), nil); !d.Equal(time.Date(2019, 12, 31, 23, 0, 0, 0, time.UTC)) {
		t.Fatalf("UTC normalization = %v", d)
	}
}
