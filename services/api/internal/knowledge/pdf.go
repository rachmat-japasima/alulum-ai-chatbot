package knowledge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	pdfInfoTimeout       = 20 * time.Second
	pdfPageTextTimeout   = 5 * time.Second
	pdfRenderTimeout     = 10 * time.Second
	pdfInfoOutputCap     = 64 * 1024
	pdfPageTextOutputCap = 2 * 1024 * 1024
	pdfRenderOutputCap   = 10 * 1024 * 1024
	pdfRenderDPI         = "150"
	pdfRenderScaleTo     = "2000"
)

type PDFInfo struct {
	Pages     int
	Encrypted bool
}

type PDFTools interface {
	Info(ctx context.Context, path string) (PDFInfo, error)
	PageText(ctx context.Context, path string, page int) (string, error)
	RenderPage(ctx context.Context, path string, page int, outDir string) ([]byte, error)
}

// PopplerPDFTools runs pinned Poppler binaries with absolute paths, fixed argv,
// a sanitized two-variable environment, and bounded time/output. It never uses
// a shell and never passes filenames through a shell.
type PopplerPDFTools struct {
	InfoBin     string
	TextBin     string
	RenderBin   string
	InfoTimeout time.Duration
	TextTimeout time.Duration
	RenderTime  time.Duration
}

func NewPopplerPDFTools() (*PopplerPDFTools, error) {
	infoBin, err := exec.LookPath("pdfinfo")
	if err != nil {
		return nil, err
	}
	textBin, err := exec.LookPath("pdftotext")
	if err != nil {
		return nil, err
	}
	renderBin, err := exec.LookPath("pdftoppm")
	if err != nil {
		return nil, err
	}
	return &PopplerPDFTools{
		InfoBin: infoBin, TextBin: textBin, RenderBin: renderBin,
		InfoTimeout: pdfInfoTimeout, TextTimeout: pdfPageTextTimeout, RenderTime: pdfRenderTimeout,
	}, nil
}

func sanitizedPDFEnv() []string {
	return []string{"LC_ALL=C", "HOME=/tmp"}
}

type cappedBuffer struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	remaining := b.limit + 1 - b.buf.Len()
	if remaining <= 0 {
		b.overflow = true
		return len(p), nil
	}
	if len(p) > remaining {
		b.buf.Write(p[:remaining])
		b.overflow = true
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (t *PopplerPDFTools) run(ctx context.Context, binary string, timeout time.Duration, limit int, args ...string) ([]byte, []byte, int, error) {
	if timeout <= 0 {
		timeout = pdfInfoTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, binary, args...)
	cmd.Env = sanitizedPDFEnv()
	cmd.Stdin = nil
	stdout := &cappedBuffer{limit: limit}
	stderr := &cappedBuffer{limit: 4096}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		switch {
		case errors.As(err, &exitErr):
			code = exitErr.ExitCode()
		case runCtx.Err() != nil:
			code = -1
		default:
			code = -2
		}
	}
	return stdout.buf.Bytes(), stderr.buf.Bytes(), code, err
}

func (t *PopplerPDFTools) Info(ctx context.Context, path string) (PDFInfo, error) {
	timeout := t.InfoTimeout
	if timeout <= 0 {
		timeout = pdfInfoTimeout
	}
	output, stderr, code, err := t.run(ctx, t.InfoBin, timeout, pdfInfoOutputCap, path)
	info := parsePDFInfo(output)
	if info.Encrypted || strings.Contains(strings.ToLower(string(stderr)), "password") {
		return info, mediaFailure(FailurePDFEncrypted, nil)
	}
	if err != nil {
		if code == -1 || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return PDFInfo{}, mediaFailure(FailurePDFToolFailed, err)
		}
		return PDFInfo{}, mediaFailure(FailurePDFCorrupt, err)
	}
	if info.Pages <= 0 {
		return PDFInfo{}, mediaFailure(FailurePDFCorrupt, nil)
	}
	return info, nil
}

func parsePDFInfo(output []byte) PDFInfo {
	var info PDFInfo
	for _, line := range strings.Split(string(output), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(key) {
		case "Pages":
			if pages, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
				info.Pages = pages
			}
		case "Encrypted":
			info.Encrypted = strings.EqualFold(strings.TrimSpace(value), "yes")
		}
	}
	return info
}

func (t *PopplerPDFTools) PageText(ctx context.Context, path string, page int) (string, error) {
	timeout := t.TextTimeout
	if timeout <= 0 {
		timeout = pdfPageTextTimeout
	}
	output, _, _, err := t.run(ctx, t.TextBin, timeout, pdfPageTextOutputCap,
		"-f", strconv.Itoa(page), "-l", strconv.Itoa(page), "-layout", "-enc", "UTF-8", path, "-")
	if err != nil {
		return "", mediaFailure(FailurePDFToolFailed, err)
	}
	if len(output) > pdfPageTextOutputCap {
		return "", mediaFailure(FailurePDFToolFailed, nil)
	}
	return string(output), nil
}

func (t *PopplerPDFTools) RenderPage(ctx context.Context, path string, page int, outDir string) ([]byte, error) {
	timeout := t.RenderTime
	if timeout <= 0 {
		timeout = pdfRenderTimeout
	}
	prefix := filepath.Join(outDir, fmt.Sprintf("page-%03d", page))
	_, _, _, err := t.run(ctx, t.RenderBin, timeout, 64,
		"-f", strconv.Itoa(page), "-l", strconv.Itoa(page), "-singlefile", "-png",
		"-r", pdfRenderDPI, "-scale-to", pdfRenderScaleTo, path, prefix)
	outPath := prefix + ".png"
	defer func() { _ = os.Remove(outPath) }()
	if err != nil {
		return nil, mediaFailure(FailurePDFRenderFailed, err)
	}
	stat, statErr := os.Stat(outPath)
	if statErr != nil || stat.Size() <= 0 || stat.Size() > pdfRenderOutputCap {
		return nil, mediaFailure(FailurePDFRenderFailed, statErr)
	}
	data, readErr := os.ReadFile(outPath)
	if readErr != nil || len(data) == 0 || len(data) > pdfRenderOutputCap {
		return nil, mediaFailure(FailurePDFRenderFailed, readErr)
	}
	return data, nil
}

// usableEmbeddedText accepts embedded text only when it is clean, printable,
// and substantial enough to be a real text layer rather than a page number or
// broken font encoding.
func usableEmbeddedText(text string) bool {
	normalized := normalizeExtractedText(text)
	if normalized == "" || !utf8.ValidString(normalized) || strings.ContainsRune(normalized, utf8.RuneError) {
		return false
	}
	total, printable, alnum, nonSpace := 0, 0, 0, 0
	for _, r := range normalized {
		total++
		if unicode.IsPrint(r) || unicode.IsSpace(r) {
			printable++
		}
		if !unicode.IsSpace(r) {
			nonSpace++
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				alnum++
			}
		}
	}
	if total == 0 || float64(printable)/float64(total) < 0.95 {
		return false
	}
	return nonSpace >= 24 && alnum >= 12
}

func normalizeExtractedText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return strings.TrimSpace(text)
}

type PDFExtractionResult struct {
	Text     string
	Media    *ExtractionMedia
	OCR      *ExtractionOCR
	Warnings []ExtractionWarning
}

type pageOCRResult struct {
	page           int
	text           string
	attempts       int
	tokensIn       int64
	tokensOut      int64
	cachedIn       int64
	energyJoules   *float64
	energyMeasured bool
	costUnits      int64
	costBasis      string
	provider       string
	model          string
	serviceTier    string
	resolvedModel  string
	tierMismatch   bool
	empty          bool
}

// ExtractPDF runs the text-first PDF pipeline: validate with Poppler, use
// embedded text per page when usable, render only fallback pages, OCR them with
// bounded concurrency, and assemble [Halaman N] markers in page order.
func ExtractPDF(ctx context.Context, data []byte, tools PDFTools, provider OCRProvider, policy IntakePolicy, concurrency int) (PDFExtractionResult, error) {
	if tools == nil || provider == nil {
		return PDFExtractionResult{}, mediaFailure(FailurePDFToolFailed, errors.New("pdf tools or provider unavailable"))
	}
	if policy.MaxPDFPages <= 0 {
		policy.MaxPDFPages = DefaultMaxPDFPages
	}
	if concurrency <= 0 {
		concurrency = DefaultOCRWorkerConcurrency
	}
	if concurrency > DefaultOCRWorkerConcurrency {
		concurrency = DefaultOCRWorkerConcurrency
	}
	dir, err := os.MkdirTemp("", "knowledge-pdf-*")
	if err != nil {
		return PDFExtractionResult{}, mediaFailure(FailurePDFToolFailed, err)
	}
	_ = os.Chmod(dir, 0o700)
	defer func() { _ = os.RemoveAll(dir) }()
	pdfPath := filepath.Join(dir, "source.pdf")
	if err := os.WriteFile(pdfPath, data, 0o600); err != nil {
		return PDFExtractionResult{}, mediaFailure(FailurePDFToolFailed, err)
	}
	info, err := tools.Info(ctx, pdfPath)
	if err != nil {
		return PDFExtractionResult{}, err
	}
	if info.Encrypted {
		return PDFExtractionResult{}, mediaFailure(FailurePDFEncrypted, nil)
	}
	if info.Pages <= 0 {
		return PDFExtractionResult{}, mediaFailure(FailurePDFCorrupt, nil)
	}
	if info.Pages > policy.MaxPDFPages {
		return PDFExtractionResult{}, mediaFailure(FailurePDFPageLimit, nil)
	}

	pageTexts := make([]string, info.Pages)
	var fallbackPages []int
	embeddedPages := 0
	for page := 1; page <= info.Pages; page++ {
		if err := ctx.Err(); err != nil {
			return PDFExtractionResult{}, mediaFailure(FailureOCRJobTimeout, err)
		}
		text, err := tools.PageText(ctx, pdfPath, page)
		if err != nil {
			return PDFExtractionResult{}, err
		}
		normalized := normalizeExtractedText(text)
		if usableEmbeddedText(normalized) {
			pageTexts[page-1] = normalized
			embeddedPages++
			continue
		}
		fallbackPages = append(fallbackPages, page)
	}
	if err := ctx.Err(); err != nil {
		return PDFExtractionResult{}, mediaFailure(FailureOCRJobTimeout, err)
	}

	ocrResults := make(map[int]pageOCRResult, len(fallbackPages))
	var mu sync.Mutex
	var firstErr error
	var wg sync.WaitGroup
	workers := concurrency
	if maxOCR := policy.MaxOCRPagesPerVersion; maxOCR > 0 && len(fallbackPages) > maxOCR {
		return PDFExtractionResult{}, mediaFailure(FailurePDFPageLimit, nil)
	}
	if len(fallbackPages) < workers {
		workers = len(fallbackPages)
	}
	pages := make(chan int)
	var cancelOnce sync.Once
	ocrCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	fail := func(err error) {
		cancelOnce.Do(func() { firstErr = err; cancel() })
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for page := range pages {
				if ocrCtx.Err() != nil {
					return
				}
				result, err := extractPDFFallbackPage(ocrCtx, pdfPath, page, dir, tools, provider, policy)
				if err != nil {
					fail(err)
					return
				}
				mu.Lock()
				ocrResults[page] = result
				mu.Unlock()
			}
		}()
	}
	for _, page := range fallbackPages {
		select {
		case pages <- page:
		case <-ocrCtx.Done():
		}
		if ocrCtx.Err() != nil {
			break
		}
	}
	close(pages)
	wg.Wait()
	if firstErr != nil {
		return PDFExtractionResult{}, firstErr
	}
	if err := ctx.Err(); err != nil {
		return PDFExtractionResult{}, mediaFailure(FailureOCRJobTimeout, err)
	}

	ocrPages, ocrEmpty := 0, 0
	var aggregate ocrPageAggregate
	var warnings []ExtractionWarning
	for page := 1; page <= info.Pages; page++ {
		if pageTexts[page-1] != "" {
			continue
		}
		result, ok := ocrResults[page]
		if !ok {
			return PDFExtractionResult{}, mediaFailure(FailureOCRResponseInvalid, nil)
		}
		ocrPages++
		if err := aggregate.add(result); err != nil {
			return PDFExtractionResult{}, err
		}
		if result.empty {
			ocrEmpty++
			warnings = append(warnings, ExtractionWarning{Code: "OCR_EMPTY_PAGE", Message: fmt.Sprintf("No text was recognized on page %d.", page)})
			pageTexts[page-1] = ""
		} else {
			pageTexts[page-1] = result.text
		}
	}

	var builder strings.Builder
	meaningful := false
	for page := 1; page <= info.Pages; page++ {
		if page > 1 {
			builder.WriteString("\n\n")
		}
		fmt.Fprintf(&builder, "[Halaman %d]\n", page)
		text := pageTexts[page-1]
		if strings.TrimSpace(text) != "" {
			meaningful = true
			builder.WriteString(text)
		}
	}
	if !meaningful {
		return PDFExtractionResult{}, mediaFailure(FailureExtractEmpty, nil)
	}
	text := builder.String()
	if err := policy.ValidateExtractionText(text); err != nil {
		code, _ := ErrorCodeOf(err)
		if code == CodeExtractionTooLarge {
			return PDFExtractionResult{}, mediaFailure(FailureExtractTooLarge, err)
		}
		return PDFExtractionResult{}, mediaFailure(FailureExtractCorrupt, err)
	}
	media := &ExtractionMedia{
		Kind: "pdf", Format: "pdf", PageCount: info.Pages,
		EmbeddedTextPages: embeddedPages, OCRPages: ocrPages, OCREmptyPages: ocrEmpty,
	}
	ocr, err := aggregate.build(provider, ocrPages)
	if err != nil {
		return PDFExtractionResult{}, err
	}
	return PDFExtractionResult{Text: text, Media: media, OCR: ocr, Warnings: warnings}, nil
}

func extractPDFFallbackPage(ctx context.Context, pdfPath string, page int, dir string, tools PDFTools, provider OCRProvider, policy IntakePolicy) (pageOCRResult, error) {
	if err := ctx.Err(); err != nil {
		return pageOCRResult{}, mediaFailure(FailureOCRJobTimeout, err)
	}
	rendered, err := tools.RenderPage(ctx, pdfPath, page, dir)
	if err != nil {
		return pageOCRResult{}, err
	}
	return recognizePage(ctx, provider, OCRPageInput{
		Data: rendered, Format: "pdfpage-png", Filename: fmt.Sprintf("page-%03d.png", page), PageIndex: page,
	}, policy, page)
}

// recognizePage applies the per-page timeout, validates the provider result,
// and normalizes the text. The provider adapter owns retries; its result
// reports how many provider calls it made.
func recognizePage(ctx context.Context, provider OCRProvider, input OCRPageInput, policy IntakePolicy, page int) (pageOCRResult, error) {
	pageTimeout := policy.OCRPageTimeout
	if pageTimeout <= 0 {
		pageTimeout = DefaultOCRPageTimeout
	}
	pageCtx, cancel := context.WithTimeout(ctx, pageTimeout)
	defer cancel()
	result, err := provider.RecognizePage(pageCtx, input)
	if err != nil {
		if ctx.Err() != nil {
			return pageOCRResult{}, mediaFailure(FailureOCRJobTimeout, ctx.Err())
		}
		if errors.Is(pageCtx.Err(), context.DeadlineExceeded) {
			return pageOCRResult{}, mediaFailure(FailureOCRTimeout, pageCtx.Err())
		}
		if _, ok := FailureCodeOf(err); ok {
			return pageOCRResult{}, err
		}
		return pageOCRResult{}, mediaFailure(FailureOCRUpstream, err)
	}
	if err := validateOCRPageResult(result); err != nil {
		return pageOCRResult{}, err
	}
	attempts := result.Attempts
	if attempts < 1 {
		attempts = 1
	}
	// NeuralWatt output has already passed the provider's cleanup pipeline
	// before this normalization point; DeepSeek output remains normalized as
	// before with no NeuralWatt cleanup applied.
	text := normalizeExtractedText(result.Text)
	identity := providerIdentity(provider)
	providerName, model, tier := OCRProviderDeepSeek, "", ""
	if identity != nil {
		providerName = identity.ProviderName()
		model = identity.ModelName()
		tier = identity.ServiceTierName()
	}
	if result.Provider != "" && result.Provider != providerName {
		return pageOCRResult{}, mediaFailure(FailureOCRResponseInvalid, nil)
	}
	if providerName == OCRProviderNameNeuralwatt {
		switch {
		case model == "":
			model = result.Model
		case result.Model != "" && result.Model != model:
			return pageOCRResult{}, mediaFailure(FailureOCRResponseInvalid, nil)
		}
		switch {
		case tier == "":
			tier = result.ServiceTier
		case result.ServiceTier != "" && result.ServiceTier != tier:
			return pageOCRResult{}, mediaFailure(FailureOCRResponseInvalid, nil)
		}
		if result.CachedInputTokens < 0 || result.CachedInputTokens > result.InputTokens {
			return pageOCRResult{}, mediaFailure(FailureOCRResponseInvalid, nil)
		}
		if result.EstimatedCostUSDScaled < 0 {
			return pageOCRResult{}, mediaFailure(FailureOCRResponseInvalid, nil)
		}
		if result.EnergyJoules != nil && (!validateFiniteNumber(*result.EnergyJoules) || *result.EnergyJoules < 0 || *result.EnergyJoules > NeuralwattOCRMaxEnergyJoules) {
			return pageOCRResult{}, mediaFailure(FailureOCRResponseInvalid, nil)
		}
	}
	return pageOCRResult{
		page: page, text: text, attempts: attempts,
		tokensIn: result.InputTokens, tokensOut: result.OutputTokens,
		cachedIn:     result.CachedInputTokens,
		energyJoules: result.EnergyJoules, energyMeasured: result.EnergyMeasured,
		costUnits: result.EstimatedCostUSDScaled, costBasis: result.CostBasis,
		provider: providerName, model: model, serviceTier: tier,
		resolvedModel: result.ResolvedModel, tierMismatch: result.TierMismatch,
		empty: text == "",
	}, nil
}

// ocrPageAggregate accumulates successful OCR pages into the provider-specific
// extraction metadata shape. Only the final successful attempt for each page
// contributes tokens/energy/cost; attempts include all page attempts/retries.
type ocrPageAggregate struct {
	provider       string
	model          string
	serviceTier    string
	attempts       int
	succeededPages int
	inputTokens    int64
	outputTokens   int64
	cachedTokens   int64
	energyJoules   float64
	allEnergy      bool
	costUnits      int64
	pagesSeen      bool
}

func (a *ocrPageAggregate) add(result pageOCRResult) error {
	if result.provider == "" {
		result.provider = OCRProviderDeepSeek
	}
	if !a.pagesSeen {
		a.provider = result.provider
		a.model = result.model
		a.serviceTier = result.serviceTier
		a.allEnergy = true
		a.pagesSeen = true
	} else if result.provider != a.provider || result.model != a.model || result.serviceTier != a.serviceTier {
		return mediaFailure(FailureOCRResponseInvalid, nil)
	}
	if result.attempts < 1 {
		return mediaFailure(FailureOCRResponseInvalid, nil)
	}
	a.attempts += result.attempts
	a.succeededPages++
	a.inputTokens += result.tokensIn
	a.outputTokens += result.tokensOut
	if a.provider == OCRProviderNameNeuralwatt {
		if !a.allEnergy {
			// remains false
		} else if result.energyMeasured && result.energyJoules != nil {
			a.energyJoules += *result.energyJoules
		} else {
			a.allEnergy = false
		}
		a.cachedTokens += result.cachedIn
		a.costUnits += result.costUnits
	}
	return nil
}

func (a *ocrPageAggregate) build(provider OCRProvider, ocrPages int) (*ExtractionOCR, error) {
	if ocrPages == 0 || !a.pagesSeen || a.succeededPages == 0 {
		return nil, nil
	}
	if a.succeededPages != ocrPages {
		return nil, mediaFailure(FailureOCRResponseInvalid, nil)
	}
	ocr := &ExtractionOCR{
		Provider: a.provider, Purpose: OCRProviderPurpose, Attempts: a.attempts,
		SucceededPages: a.succeededPages, InputTokens: a.inputTokens, OutputTokens: a.outputTokens,
	}
	if a.provider == OCRProviderNameNeuralwatt {
		identity := providerIdentity(provider)
		model, tier := a.model, a.serviceTier
		if identity != nil {
			if identity.ProviderName() != OCRProviderNameNeuralwatt {
				return nil, mediaFailure(FailureOCRResponseInvalid, nil)
			}
			if model == "" {
				model = identity.ModelName()
			} else if model != identity.ModelName() {
				return nil, mediaFailure(FailureOCRResponseInvalid, nil)
			}
			if tier == "" {
				tier = identity.ServiceTierName()
			} else if tier != identity.ServiceTierName() {
				return nil, mediaFailure(FailureOCRResponseInvalid, nil)
			}
		}
		if model != NeuralwattOCRModelAlias || (tier != OCRServiceTierFlex10 && tier != OCRServiceTierFlex35) {
			return nil, mediaFailure(FailureOCRResponseInvalid, nil)
		}
		cached := a.cachedTokens
		cost := ocrCostFloat64FromUnits(a.costUnits)
		ocr.Model = model
		ocr.ServiceTier = tier
		ocr.CachedInputTokens = &cached
		ocr.EstimatedCostUSD = &cost
		if a.allEnergy {
			energy := a.energyJoules
			ocr.EnergyJoules = &energy
		}
	}
	if err := ValidateExtractionOCR(ocr); err != nil {
		return nil, mediaFailure(FailureOCRResponseInvalid, err)
	}
	return ocr, nil
}

func validateOCRPageResult(result OCRPageResult) error {
	if result.PageCount != 1 {
		return mediaFailure(FailureOCRResponseInvalid, nil)
	}
	switch result.FinishReason {
	case "stop":
	case "length":
		return mediaFailure(FailureOCRTextTruncated, nil)
	default:
		return mediaFailure(FailureOCRResponseInvalid, nil)
	}
	if result.InputTokens < 0 || result.OutputTokens < 0 || result.TotalTokens < 0 ||
		result.InputTokens > 10_000_000 || result.OutputTokens > 10_000_000 || result.TotalTokens > 10_000_000 {
		return mediaFailure(FailureOCRResponseInvalid, nil)
	}
	if !utf8.ValidString(result.Text) {
		return mediaFailure(FailureOCRResponseInvalid, nil)
	}
	return nil
}

// ExtractImage runs the single-page image OCR path (no [Halaman N] marker).
func ExtractImage(ctx context.Context, data []byte, info SourceInfo, provider OCRProvider, policy IntakePolicy) (PDFExtractionResult, error) {
	if provider == nil {
		return PDFExtractionResult{}, mediaFailure(FailureOCRUpstream, errors.New("ocr provider unavailable"))
	}
	format, width, height, err := ImageDimensions(data)
	if err != nil {
		return PDFExtractionResult{}, mediaFailure(FailureImageDecodeError, err)
	}
	if format != info.Format {
		return PDFExtractionResult{}, mediaFailure(FailureImageDecodeError, nil)
	}
	filename := "source." + string(format)
	result, err := recognizePage(ctx, provider, OCRPageInput{Data: data, Format: string(format), Filename: filename, PageIndex: 1}, policy, 1)
	if err != nil {
		return PDFExtractionResult{}, err
	}
	if result.empty {
		return PDFExtractionResult{}, mediaFailure(FailureExtractEmpty, nil)
	}
	if err := policy.ValidateExtractionText(result.text); err != nil {
		if code, _ := ErrorCodeOf(err); code == CodeExtractionTooLarge {
			return PDFExtractionResult{}, mediaFailure(FailureExtractTooLarge, err)
		}
		return PDFExtractionResult{}, mediaFailure(FailureExtractEmpty, err)
	}
	w := width
	h := height
	var aggregate ocrPageAggregate
	if err := aggregate.add(result); err != nil {
		return PDFExtractionResult{}, err
	}
	ocr, err := aggregate.build(provider, 1)
	if err != nil {
		return PDFExtractionResult{}, err
	}
	return PDFExtractionResult{
		Text: result.text,
		Media: &ExtractionMedia{
			Kind: "image", Format: string(format), PageCount: 1, Width: &w, Height: &h,
			OCRPages: 1, OCREmptyPages: 0,
		},
		OCR: ocr,
	}, nil
}
