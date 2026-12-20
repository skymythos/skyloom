package knowledgequality

import (
	"sort"
	"strconv"
	"strings"
)

// Summarize projects de-duplicated facts into one metric series. If the input
// contains incompatible evaluator series, evaluation ratios stay unknown;
// callers that need every series should partition with EvaluationSeries.
func Summarize(events []Event) Metrics {
	events = deduplicate(events)
	result := Metrics{}
	retrievals := map[string]Event{}
	successfulEvidence := map[string]struct{}{}
	reportedEvidence := map[string]struct{}{}
	evaluations := map[string]Event{}
	series := ""
	mixedSeries := false
	for _, event := range events {
		if isRetrieval(event) {
			key := strings.TrimSpace(event.EvidenceID)
			if key == "" {
				key = event.ID
			}
			retrievals[key] = event
		}
		if event.Name == "skill.reported" && event.EvidenceID != "" {
			reportedEvidence[event.EvidenceID] = struct{}{}
		}
		if event.Evaluation != nil {
			key := evaluationKey(*event.Evaluation)
			if series == "" {
				series = key
			} else if series != key {
				mixedSeries = true
			}
			sampleKey := event.EvidenceID
			if sampleKey == "" {
				sampleKey = event.ID
			}
			if existing, ok := evaluations[sampleKey]; !ok || event.At.After(existing.At) {
				evaluations[sampleKey] = event
			}
		}
	}
	result.Queries = len(retrievals)
	for _, event := range retrievals {
		if event.Outcome == "failed" {
			result.Failures++
		}
		if event.Outcome == "succeeded" {
			if event.EvidenceID != "" {
				successfulEvidence[event.EvidenceID] = struct{}{}
			}
			result.ReportCoverage.Denominator++
			result.EvaluationCoverage.Denominator++
			if _, ok := reportedEvidence[event.EvidenceID]; ok {
				result.ReportCoverage.Numerator++
			}
			result.NoResults.Denominator++
			if len(event.Hits) == 0 {
				result.NoResults.Numerator++
			}
		}
	}
	result.NoResults.Value = ratioValue(result.NoResults)
	result.ReportCoverage.Value = ratioValue(result.ReportCoverage)
	// 不同 K 或评估版本不能合并分值，但已完成评估的证据仍计入覆盖率。
	for _, event := range evaluations {
		if _, eligible := successfulEvidence[event.EvidenceID]; eligible && hasQualityJudgment(event.Evaluation) {
			result.EvaluationCoverage.Numerator++
		}
	}
	if !mixedSeries {
		for _, event := range evaluations {
			evaluation := event.Evaluation
			if _, eligible := successfulEvidence[event.EvidenceID]; !eligible {
				continue
			}
			if evaluation.RelevantTotal != nil && *evaluation.RelevantTotal > 0 {
				result.Recall.Numerator += evaluation.RelevantRetrieved
				result.Recall.Denominator += *evaluation.RelevantTotal
			}
			if evaluation.RetrievedJudged > 0 {
				result.Precision.Numerator += evaluation.RelevantRetrieved
				result.Precision.Denominator += evaluation.RetrievedJudged
			}
			if evaluation.AnswerCorrect != nil && !isSelfReport(evaluation.Source) {
				result.AnswerAccuracy.Denominator++
				if *evaluation.AnswerCorrect {
					result.AnswerAccuracy.Numerator++
				}
			}
		}
	}
	result.Recall.Value = ratioValue(result.Recall)
	result.Precision.Value = ratioValue(result.Precision)
	result.AnswerAccuracy.Value = ratioValue(result.AnswerAccuracy)
	result.EvaluationCoverage.Value = ratioValue(result.EvaluationCoverage)
	return result
}

func hasQualityJudgment(evaluation *Evaluation) bool {
	return evaluation.RelevantTotal != nil ||
		evaluation.RetrievedJudged > 0 || evaluation.AnswerCorrect != nil && !isSelfReport(evaluation.Source)
}

// EvaluationSeries partitions events by evaluator source, evaluator version,
// dataset version and K so incompatible definitions are never added together.
func EvaluationSeries(events []Event) map[string][]Event {
	result := map[string][]Event{}
	for _, event := range deduplicate(events) {
		if event.Evaluation == nil {
			continue
		}
		key := event.WorkspaceID + "\x00" + evaluationKey(*event.Evaluation)
		result[key] = append(result[key], event)
	}
	return result
}

func deduplicate(events []Event) []Event {
	byID := map[string]Event{}
	for index, event := range events {
		key := event.ID
		if key == "" {
			key = "index:" + strconv.Itoa(index)
		}
		if existing, ok := byID[key]; !ok || event.At.After(existing.At) {
			byID[key] = event
		}
	}
	result := make([]Event, 0, len(byID))
	for _, event := range byID {
		result = append(result, event)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].At.Before(result[j].At) })
	return result
}

func isRetrieval(event Event) bool {
	return event.Name == "retrieval.completed" || event.Name == "retrieval.failed"
}
func isSelfReport(source string) bool {
	source = strings.ToLower(strings.TrimSpace(source))
	return source == "self" || source == "agent_self_report" || source == "skill"
}
func evaluationKey(e Evaluation) string {
	return strings.Join([]string{e.Source, e.Version, e.DatasetVersion, strconv.Itoa(e.K)}, "\x00")
}
func ratioValue(r Ratio) *float64 {
	if r.Denominator == 0 {
		return nil
	}
	value := float64(r.Numerator) / float64(r.Denominator)
	return &value
}
