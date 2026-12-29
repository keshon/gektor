package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Keep the initial baseline small and explicit. Changes to these scenarios are
// experiment changes, not a way to improve an existing score.
var coreProbes = []string{
	"05-patch-unique", "09-grep-then-edit", "13-dev-server-trap",
	"18-overflow-recovery", "23-browser-unavailable", "24-nested-skills",
	"25-ledger-repair",
}

func selectSuite(probes []Probe, name string) ([]Probe, error) {
	if name == "" {
		return probes, nil
	}
	names := coreProbes
	if name == "repeat" {
		names = []string{"09-grep-then-edit", "18-overflow-recovery", "51-selective-undo"}
	} else if name == "workflows" {
		names = []string{"26-workflow-success", "27-workflow-icc", "28-workflow-invalid", "29-workflow-existing", "43-social-workflow"}
	} else if name == "pipelines" {
		names = []string{"30-workflow-compose", "31-workflow-schedule"}
	} else if name == "documents" {
		names = []string{"33-documents-read", "34-documents-workflow", "39-documents-continuation"}
	} else if name == "visual" {
		names = []string{"32-visual-attachment", "50-image-compare-contract"}
	} else if name == "delegation" {
		names = []string{"35-delegate-review", "36-delegate-repair"}
	} else if name == "media" {
		names = []string{"40-media-status", "41-media-transcript", "42-media-workflow", "44-media-download", "46-media-source-selection", "47-media-audio-format", "48-media-claim-evidence", "49-media-track-defaults"}
	} else if name == "media-decisions" {
		names = []string{"46-media-source-selection", "47-media-audio-format", "48-media-claim-evidence"}
	} else if name == "memory" {
		names = []string{"37-session-retrieval", "38-prompt-evidence", "45-assistant-role"}
	} else if name != "core" {
		return nil, fmt.Errorf("unknown suite %q; available: core, repeat, workflows, pipelines, visual, documents, delegation, memory, media, media-decisions", name)
	}
	selected := make([]Probe, 0, len(coreProbes))
	for _, wanted := range names {
		found := false
		for _, p := range probes {
			if p.Name == wanted {
				selected = append(selected, p)
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("%s suite is missing probe %s", name, wanted)
		}
	}
	return selected, nil
}

type baselineStats struct {
	Repeats          *repeatStats `json:"repeats,omitempty"`
	Scored           int          `json:"scored"`
	Passed           int          `json:"passed"`
	Errors           int          `json:"errors"`
	Skipped          int          `json:"skipped"`
	MedianSeconds    float64      `json:"median_seconds"`
	MedianSteps      float64      `json:"median_steps"`
	PromptTokens     int64        `json:"prompt_tokens"`
	CachedTokens     int64        `json:"cached_tokens"`
	CompletionTokens int64        `json:"completion_tokens"`
	ToolFailures     int          `json:"tool_failures"`
	Clarifications   int          `json:"clarification_calls"`
}

type repeatStats struct {
	MinSteps          int  `json:"min_steps"`
	MaxSteps          int  `json:"max_steps"`
	DistinctAnswers   int  `json:"distinct_final_answers"`
	DistinctSequences int  `json:"distinct_tool_sequences"`
	AllPassed         bool `json:"all_passed"`
}

// Only comparable attempts within one probe contribute to variation.
// Missing answers are failures or absent evidence, never identical answers.
func compareRepeats(rows []Result) *repeatStats {
	answers := make(map[string]bool)
	sequences := make(map[string]bool)
	stats := repeatStats{AllPassed: true}
	scored := 0
	for _, row := range rows {
		if row.Errored || row.Skipped {
			stats.AllPassed = false
			continue
		}
		if scored == 0 || row.Steps < stats.MinSteps {
			stats.MinSteps = row.Steps
		}
		scored++
		stats.MaxSteps = max(stats.MaxSteps, row.Steps)
		stats.AllPassed = stats.AllPassed && row.Passed
		if row.FinalAnswerSHA256 != "" {
			answers[row.FinalAnswerSHA256] = true
		}
		key := strings.Join(row.ToolSequence, "\x00")
		sequences[key] = true
	}
	if scored < 2 {
		return nil
	}
	stats.DistinctAnswers = len(answers)
	stats.DistinctSequences = len(sequences)
	return &stats
}

type baselineReport struct {
	Results string                   `json:"results"`
	Overall baselineStats            `json:"overall"`
	Probes  map[string]baselineStats `json:"probes"`
}

func aggregateRuns(runs []Result) baselineStats {
	var s baselineStats
	var seconds, steps []float64
	for _, r := range runs {
		if r.Errored {
			s.Errors++
			continue
		}
		if r.Skipped {
			s.Skipped++
			continue
		}
		s.Scored++
		if r.Passed {
			s.Passed++
		}
		seconds = append(seconds, r.Seconds)
		steps = append(steps, float64(r.Steps))
		s.PromptTokens += r.PromptTokens
		s.CachedTokens += r.CachedTokens
		s.CompletionTokens += r.CompletionTokens
		for _, n := range r.ToolFailures {
			s.ToolFailures += n
		}
		s.Clarifications += r.Tools["ask_user"]
	}
	s.MedianSeconds = median(seconds)
	s.MedianSteps = median(steps)
	return s
}

func median(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sort.Float64s(values)
	i := len(values) / 2
	if len(values)%2 == 1 {
		return values[i]
	}
	return (values[i-1] + values[i]) / 2
}

func writeSummary(dir string, runs []Result) error {
	byProbe := map[string][]Result{}
	for _, r := range runs {
		byProbe[r.Probe] = append(byProbe[r.Probe], r)
	}
	report := baselineReport{Results: "results.jsonl", Overall: aggregateRuns(runs), Probes: map[string]baselineStats{}}
	for name, rows := range byProbe {
		stats := aggregateRuns(rows)
		stats.Repeats = compareRepeats(rows)
		report.Probes[name] = stats
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "summary.json"), data, 0644)
}
