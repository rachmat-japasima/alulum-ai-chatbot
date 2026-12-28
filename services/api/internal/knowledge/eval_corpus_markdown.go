package knowledge

import (
	"fmt"
	"strings"
)

// RenderEvalCorpusMarkdown renders the section 7/11.8 artifact without chunk
// text, prompts, provider responses, endpoints, or credentials.
func RenderEvalCorpusMarkdown(report EvalCorpusReport) []byte {
	var out strings.Builder
	out.WriteString("# Gate 3A Real-Corpus Retrieval Evaluation\n\n")
	fmt.Fprintf(&out, "- Report version: `%s`\n", report.ReportVersion)
	fmt.Fprintf(&out, "- Execution mode: `%s`\n", report.ExecutionMode)
	fmt.Fprintf(&out, "- As of: `%s`\n", report.AsOf)
	fmt.Fprintf(&out, "- Label provenance: `%s` (locked `%s`)\n", report.LabelProvenance, report.LabelsLockedAt)
	fmt.Fprintf(&out, "- Started: `%s`\n", report.StartedAt)
	fmt.Fprintf(&out, "- Finished: `%s`\n", report.FinishedAt)
	fmt.Fprintf(&out, "- Report SHA-256: `%s`\n\n", report.ReportSHA256)

	out.WriteString("## Integrity\n\n")
	fmt.Fprintf(&out, "- Manifest SHA-256: `%s`\n", report.ManifestSHA256)
	fmt.Fprintf(&out, "- Corpus SHA-256: `%s`\n", report.CorpusHash)
	fmt.Fprintf(&out, "- Schema SHA-256: `%s`\n", report.SchemaHash)
	fmt.Fprintf(&out, "- Code SHA: `%s`\n", report.CodeSHA)
	fmt.Fprintf(&out, "- pgvector: `%s`\n", report.PgvectorVersion)
	if report.FrozenVectorsSHA256 != "" {
		fmt.Fprintf(&out, "- Frozen vectors SHA-256: `%s`\n", report.FrozenVectorsSHA256)
	}
	fmt.Fprintf(&out, "- RRF k: `%d`; RRF FTS/vector weights: `%.4f` / `%.4f`; candidate pool: `%d`; max results: `%d`; dimensions: `%d`; HNSW ef_search: `%d`; vector budget: `%dms`; bootstrap iterations: `%d`\n\n",
		report.Constants.RRFK, report.Constants.RRFFTSWeight, report.Constants.RRFVectorWeight,
		report.Constants.CandidatePool, report.Constants.MaxResults,
		report.Constants.ExpectedDimensions, report.Constants.HNSWEFSearch,
		report.Constants.VectorBudgetMS, report.Constants.BootstrapIterations)

	out.WriteString("## Profiles\n\n")
	out.WriteString("| Profile | Provider | Model | Role | Adapter | Query format | Cosine floor |\n")
	out.WriteString("|---|---|---|---|---|---|---:|\n")
	for _, profile := range report.Profiles {
		fmt.Fprintf(&out, "| `%s` | `%s` | `%s` | `%s` | `%s` | `%s` | %.4f |\n",
			profile.ID, profile.Provider, profile.Model, profile.Role, profile.AdapterVersion,
			strings.ReplaceAll(profile.QueryFormat, "|", "\\|"), profile.MinCosineSimilarity)
	}
	out.WriteString("\n## Aggregate results\n\n")
	out.WriteString("| Mode | Profile | Recall@5 (95% CI) | MRR@5 (95% CI) | nDCG@5 (95% CI) | No-answer empty | Misleading proxy | Leakage | p50 / p95 ms |\n")
	out.WriteString("|---|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, mode := range report.Modes {
		fmt.Fprintf(&out, "| `%s` | `%s` | %s | %s | %s | %s | %s | %d | %.3f / %.3f |\n",
			mode.Mode, mode.ProfileID,
			formatMetricCI(mode.Metrics.RecallAt5, mode.Metrics.RecallAt5CI95),
			formatMetricCI(mode.Metrics.MRRAt5, mode.Metrics.MRRAt5CI95),
			formatMetricCI(mode.Metrics.NDCGAt5, mode.Metrics.NDCGAt5CI95),
			formatMetricCI(mode.Metrics.NoAnswerEmptyRate, mode.Metrics.NoAnswerEmptyRateCI95),
			formatMetricCI(mode.Metrics.MisleadingEvidenceRate, mode.Metrics.MisleadingEvidenceRateCI95),
			mode.Metrics.LeakageViolations, mode.Latency.P50MS, mode.Latency.P95MS)
	}
	out.WriteString("\n## Per-bucket and per-split results\n")
	for _, mode := range report.Modes {
		fmt.Fprintf(&out, "\n### `%s`\n\n", mode.Mode)
		out.WriteString("| Group | Recall@5 (95% CI) | MRR@5 (95% CI) | nDCG@5 (95% CI) | No-answer empty | Misleading proxy | Leakage |\n")
		out.WriteString("|---|---:|---:|---:|---:|---:|---:|\n")
		for _, bucket := range sortedStringKeys(evalBuckets) {
			metrics := mode.Buckets[bucket]
			fmt.Fprintf(&out, "| bucket:`%s` | %s | %s | %s | %s | %s | %d |\n",
				bucket, formatMetricCI(metrics.RecallAt5, metrics.RecallAt5CI95),
				formatMetricCI(metrics.MRRAt5, metrics.MRRAt5CI95),
				formatMetricCI(metrics.NDCGAt5, metrics.NDCGAt5CI95),
				formatMetricCI(metrics.NoAnswerEmptyRate, metrics.NoAnswerEmptyRateCI95),
				formatMetricCI(metrics.MisleadingEvidenceRate, metrics.MisleadingEvidenceRateCI95), metrics.LeakageViolations)
		}
		for _, split := range []string{"dev", "test"} {
			metrics := mode.Splits[split]
			fmt.Fprintf(&out, "| split:`%s` | %s | %s | %s | %s | %s | %d |\n",
				split, formatMetricCI(metrics.RecallAt5, metrics.RecallAt5CI95),
				formatMetricCI(metrics.MRRAt5, metrics.MRRAt5CI95),
				formatMetricCI(metrics.NDCGAt5, metrics.NDCGAt5CI95),
				formatMetricCI(metrics.NoAnswerEmptyRate, metrics.NoAnswerEmptyRateCI95),
				formatMetricCI(metrics.MisleadingEvidenceRate, metrics.MisleadingEvidenceRateCI95), metrics.LeakageViolations)
		}
	}

	out.WriteString("\n## Provider usage and cost\n\n")
	out.WriteString("| Profile | Documents / batches | Queries | Observed input / total tokens | Estimated input tokens | Latency ms | Response models | Cost |\n")
	out.WriteString("|---|---:|---:|---:|---:|---:|---|---|\n")
	for _, usage := range report.ProviderUsage {
		cost := "not calculated"
		if usage.Cost.Amount != nil {
			cost = fmt.Sprintf("%s %.6f", usage.Cost.Currency, *usage.Cost.Amount)
		}
		fmt.Fprintf(&out, "| `%s` | %d / %d | %d | %d / %d | %d | %.3f | `%s` | %s |\n",
			usage.ProfileID, usage.DocumentInputs, usage.DocumentBatches, usage.QueryRequests,
			usage.ObservedInputTokens, usage.ObservedTotalTokens, usage.EstimatedInputTokens,
			usage.ProviderLatencyMS, strings.Join(usage.ResponseModels, ", "), cost)
	}
	if len(report.ProviderUsage) > 0 {
		fmt.Fprintf(&out, "\nCost basis: %s.\n", report.ProviderUsage[0].Cost.Basis)
	}

	if len(report.VerifierUsage) > 0 {
		out.WriteString("\n## Verifier usage and cost\n\n")
		out.WriteString("| Mode | Profile | Provider | Model | Prompt | Source | Calls | Sufficient | Insufficient | Errors | Fallbacks | Observed input / output / total tokens | Verifier latency ms | Response models | Cost |\n")
		out.WriteString("|---|---|---|---|---|---|---:|---:|---:|---:|---:|---:|---:|---|---|\n")
		for _, usage := range report.VerifierUsage {
			cost := "not calculated"
			if usage.Cost.Amount != nil {
				cost = fmt.Sprintf("%s %.6f", usage.Cost.Currency, *usage.Cost.Amount)
			}
			responseModels := make([]string, len(usage.ResponseModels))
			for index, model := range usage.ResponseModels {
				responseModels[index] = sanitizeVerifierResponseModel(model)
			}
			fmt.Fprintf(&out, "| `%s` | `%s` | `%s` | `%s` | `%s` | `%s` | %d | %d | %d | %d | %d | %d / %d / %d | %.3f | `%s` | %s |\n",
				usage.Mode, usage.ProfileID, usage.Provider, usage.Model, usage.PromptVersion, usage.Source,
				usage.Calls, usage.Sufficient, usage.Insufficient, usage.Errors, usage.Fallbacks,
				usage.InputTokens, usage.OutputTokens, usage.TotalTokens, usage.LatencyMS,
				strings.Join(responseModels, ", "), cost)
		}
		if report.VerifierUsage[0].Cost.Basis != "" {
			fmt.Fprintf(&out, "\nVerifier cost basis: %s.\n", report.VerifierUsage[0].Cost.Basis)
		}
	}

	out.WriteString("\n## Provider drift\n\n")
	fmt.Fprintf(&out, "- Compared: `%t`\n", report.ProviderDrift.Compared)
	if report.ProviderDrift.ComparedToCacheSHA256 != "" {
		fmt.Fprintf(&out, "- Previous cache SHA-256: `%s`\n", report.ProviderDrift.ComparedToCacheSHA256)
	}
	fmt.Fprintf(&out, "- Document vectors: `%d` compared, `%d` changed\n", report.ProviderDrift.DocumentVectorsCompared, report.ProviderDrift.DocumentVectorsChanged)
	fmt.Fprintf(&out, "- Query vectors: `%d` compared, `%d` changed\n", report.ProviderDrift.QueryVectorsCompared, report.ProviderDrift.QueryVectorsChanged)
	fmt.Fprintf(&out, "- Max absolute delta: `%.9f`; model drift: `%t`\n", report.ProviderDrift.MaxAbsDelta, report.ProviderDrift.ModelDrift)
	for _, note := range report.ProviderDrift.Notes {
		fmt.Fprintf(&out, "- %s\n", note)
	}

	out.WriteString("\n## Per-query top-5 results\n")
	for _, mode := range report.Modes {
		fmt.Fprintf(&out, "\n### `%s`\n\n", mode.Mode)
		out.WriteString("| Query | Split | Bucket | Expected | Path | Outcome | Verifier | Latency ms | Top-5 `chunk_id(rank:score)` |\n")
		out.WriteString("|---|---|---|---|---|---|---|---:|---|\n")
		for _, question := range mode.Questions {
			items := make([]string, 0, len(question.ReturnedChunkIDs))
			for index, id := range question.ReturnedChunkIDs {
				score := 0.0
				if index < len(question.Scores) {
					score = question.Scores[index]
				}
				rank := index + 1
				if index < len(question.Ranks) {
					rank = question.Ranks[index]
				}
				items = append(items, fmt.Sprintf("`%s`(%d:%.6f)", id, rank, score))
			}
			if len(items) == 0 {
				items = append(items, "empty")
			}
			verifier := "-"
			if question.VerifierOutcome != "" || question.VerifierErrorCode != "" {
				verifier = question.VerifierOutcome
				if question.VerifierVerdict != "" {
					verifier = question.VerifierVerdict + "/" + verifier
				}
				if question.VerifierErrorCode != "" {
					verifier += "(" + question.VerifierErrorCode + ")"
				}
			}
			fmt.Fprintf(&out, "| `%s` | `%s` | `%s` | `%s` | `%s` | `%s` | `%s` | %.3f | %s |\n",
				question.ID, question.Split, question.Bucket, question.ExpectedOutcome,
				question.RetrievalPath, question.RetrievalOutcome, verifier, question.LatencyMS, strings.Join(items, " "))
		}
	}

	out.WriteString("\n## Notes\n\n")
	for _, note := range report.Notes {
		fmt.Fprintf(&out, "- %s\n", note)
	}
	return []byte(out.String())
}

func formatMetricCI(value float64, interval EvalCorpusConfidenceInterval) string {
	return fmt.Sprintf("%.4f [%.4f, %.4f]", value, interval.Lower, interval.Upper)
}
