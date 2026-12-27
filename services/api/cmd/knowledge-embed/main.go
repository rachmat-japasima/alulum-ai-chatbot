package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/config"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/embedding"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/knowledge"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: knowledge-embed <backfill|status|requeue|evaluate|evaluate-corpus> [flags]")
	}
	command := args[0]
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	profileValue := flags.String("profile", "", "embedding profile UUID")
	dryRun := flags.Bool("dry-run", false, "report backfill counts without enqueueing jobs")
	maxAttempts := flags.Int("max-attempts", 0, "maximum embedding attempts (1-5); defaults to config")
	manifest := flags.String("manifest", "", "evaluation manifest path")
	output := flags.String("output", "", "evaluation report output path")
	asOf := flags.String("as-of", "", "real-corpus evaluation as-of date (YYYY-MM-DD)")
	markdown := flags.String("markdown", "", "real-corpus Markdown report output path")
	frozenVectors := flags.String("frozen-vectors", "", "frozen vector cache path (read when present; written after live generation)")
	refreshVectors := flags.Bool("refresh-vectors", false, "call live providers, compare drift against --frozen-vectors, and replace the cache")
	weightedHybrid := flags.Bool("weighted-hybrid", false, "add hybrid_weighted evaluation mode using configured RRF weights")
	rrfFTSWeight := flags.Float64("rrf-fts-weight", 0, "override KNOWLEDGE_RRF_FTS_WEIGHT for evaluation")
	rrfVectorWeight := flags.Float64("rrf-vector-weight", 0, "override KNOWLEDGE_RRF_VECTOR_WEIGHT for evaluation")
	verifierCache := flags.String("verifier-cache", "", "cached verifier verdicts JSON; adds hybrid_with_verifier mode without provider calls")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	explicitFlags := map[string]bool{}
	flags.Visit(func(flag *flag.Flag) { explicitFlags[flag.Name] = true })

	if command == "evaluate" {
		// Fixture evaluation is offline and must not require database or
		// provider configuration.
		if strings.TrimSpace(*manifest) == "" {
			return errors.New("--manifest is required")
		}
		report, err := knowledge.RunFixtureEvaluationFile(*manifest)
		if err != nil {
			return err
		}
		if strings.TrimSpace(*output) != "" {
			encoded, err := json.MarshalIndent(report, "", "  ")
			if err != nil {
				return err
			}
			if err := os.WriteFile(*output, append(encoded, '\n'), 0o644); err != nil {
				return err
			}
			return writeJSON(stdout, map[string]any{"output": *output, "report_sha256": report.ReportSHA256})
		}
		return writeJSON(stdout, report)
	}
	if command == "evaluate-corpus" {
		evalCfg, err := config.LoadEmbeddingEval()
		if err != nil {
			return err
		}
		if !evalCfg.Live {
			return errors.New("real-corpus evaluation is disabled; set KNOWLEDGE_EMBEDDING_EVAL_LIVE=true explicitly")
		}
		weights := knowledge.RRFWeights{FTS: evalCfg.RRFFTSWeight, Vector: evalCfg.RRFVectorWeight}
		if explicitFlags["rrf-fts-weight"] {
			if !validRRFWeightFlag(*rrfFTSWeight) {
				return errors.New("--rrf-fts-weight must be finite and non-negative")
			}
			weights.FTS = *rrfFTSWeight
		}
		if explicitFlags["rrf-vector-weight"] {
			if !validRRFWeightFlag(*rrfVectorWeight) {
				return errors.New("--rrf-vector-weight must be finite and non-negative")
			}
			weights.Vector = *rrfVectorWeight
		}
		if weights.Validate() != nil {
			return errors.New("RRF weights must be finite and non-negative")
		}
		var verifier knowledge.EvidenceVerifier
		verifierIdentity := knowledge.VerifierIdentity{}
		verifierSource := ""
		if strings.TrimSpace(*verifierCache) != "" {
			rawVerifierCache, readErr := os.ReadFile(*verifierCache)
			if readErr != nil {
				return errors.New("read verifier cache")
			}
			cache, decodeErr := knowledge.DecodeEvalVerifierCache(rawVerifierCache)
			if decodeErr != nil {
				return decodeErr
			}
			cached, cacheErr := knowledge.NewCachedVerifier(&cache)
			if cacheErr != nil {
				return cacheErr
			}
			verifier = cached
			verifierIdentity = knowledge.VerifierIdentity{Provider: cache.Provider, Model: cache.Model, PromptVersion: cache.PromptVersion}
			verifierSource = knowledge.EvalVerifierSourceCached
		}
		usage := knowledge.NewEvalProviderUsageRecorder()
		providers := embedding.Providers{Config: embedding.ProviderConfig{
			VoyageAPIKey: evalCfg.VoyageAPIKey, VoyageBaseURL: evalCfg.VoyageAPIBaseURL,
			NeuralWattAPIKey: evalCfg.NeuralWattAPIKey, NeuralWattBaseURL: evalCfg.NeuralWattAPIBaseURL,
			RequestTimeout: evalCfg.ProviderTimeout, MaxAttempts: evalCfg.ProviderMaxAttempts,
			RetryBaseDelay: evalCfg.ProviderRetryBase, Observer: usage,
		}}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		result, err := knowledge.RunEvalCorpus(ctx, knowledge.EvalCorpusRunOptions{
			Live: evalCfg.Live, ManifestPath: *manifest, AsOf: *asOf,
			FrozenVectorsPath: *frozenVectors, RefreshVectors: *refreshVectors,
			AdminDatabaseURL: evalCfg.AdminDatabaseURL, Providers: providers, Usage: usage,
			Batch: evalCfg.ProviderBatch, VectorBudget: evalCfg.VectorBudget,
			WeightedHybrid: *weightedHybrid, RRFWeights: &weights,
			Verifier: verifier, VerifierIdentity: verifierIdentity, VerifierSource: verifierSource,
		})
		if err != nil {
			return err
		}
		if result.FrozenVectors != nil {
			if err := writeFrozenVectorCache(*frozenVectors, result.FrozenVectors); err != nil {
				return err
			}
		}
		if strings.TrimSpace(*markdown) != "" {
			if err := os.WriteFile(*markdown, knowledge.RenderEvalCorpusMarkdown(result.Report), 0o644); err != nil {
				return errors.New("write Markdown evaluation report")
			}
		}
		if strings.TrimSpace(*output) != "" {
			if err := writeArtifact(*output, result.Report); err != nil {
				return err
			}
			summary := map[string]any{"output": *output, "report_sha256": result.Report.ReportSHA256}
			if strings.TrimSpace(*markdown) != "" {
				summary["markdown"] = *markdown
			}
			if result.FrozenVectors != nil {
				summary["frozen_vectors"] = *frozenVectors
			}
			return writeJSON(stdout, summary)
		}
		return writeJSON(stdout, result.Report)
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if *maxAttempts == 0 {
		*maxAttempts = cfg.KnowledgeEmbeddingMaxAttempts
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer func() { _ = client.Close() }()
	repo := knowledge.NewPostgresIntakeRepository(client.DB)
	repo.ConfigureEmbeddingMaxAttempts(cfg.KnowledgeEmbeddingMaxAttempts)

	switch command {
	case "backfill":
		profileID, err := requiredProfile(*profileValue)
		if err != nil {
			return err
		}
		if *maxAttempts < 1 || *maxAttempts > knowledge.EmbeddingMaxAttemptsLimit {
			return fmt.Errorf("--max-attempts must be between 1 and %d", knowledge.EmbeddingMaxAttemptsLimit)
		}
		result, err := repo.BackfillEmbeddings(ctx, knowledge.EmbeddingBackfillInput{ProfileID: profileID, DryRun: *dryRun, MaxAttempts: *maxAttempts})
		if err != nil {
			return err
		}
		return writeJSON(stdout, result)
	case "status":
		var profileID *uuid.UUID
		if strings.TrimSpace(*profileValue) != "" {
			parsed, err := requiredProfile(*profileValue)
			if err != nil {
				return err
			}
			profileID = &parsed
		}
		result, err := repo.EmbeddingStatus(ctx, profileID, time.Now().UTC())
		if err != nil {
			return err
		}
		return writeJSON(stdout, result)
	case "requeue":
		profileID, err := requiredProfile(*profileValue)
		if err != nil {
			return err
		}
		result, err := repo.RequeueEmbeddingJobs(ctx, knowledge.RequeueEmbeddingInput{ProfileID: profileID})
		if err != nil {
			return err
		}
		return writeJSON(stdout, result)
	default:
		return fmt.Errorf("unknown command %q", command)
	}
}

func validRRFWeightFlag(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0
}

func requiredProfile(raw string) (uuid.UUID, error) {
	profileID, err := uuid.Parse(strings.TrimSpace(raw))
	if err != nil || profileID == uuid.Nil {
		return uuid.Nil, errors.New("--profile must be a valid embedding profile UUID")
	}
	return profileID, nil
}

func writeJSON(writer io.Writer, value any) error {
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	_, err = writer.Write(append(encoded, '\n'))
	return err
}

func writeArtifact(path string, value any) error {
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return errors.New("encode evaluation artifact")
	}
	if err := os.WriteFile(path, append(encoded, '\n'), 0o644); err != nil {
		return errors.New("write evaluation artifact")
	}
	return nil
}

func writeFrozenVectorCache(path string, cache *knowledge.EvalVectorCache) error {
	encoded, err := json.Marshal(cache)
	if err != nil {
		return errors.New("encode frozen vector cache")
	}
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		return errors.New("write frozen vector cache")
	}
	return nil
}
