package knowledgequality

import (
	"testing"
	"time"
)

func TestMixedEvaluationKPreservesRealCoverageWithoutMergingScores(t *testing.T) {
	now := time.Now().UTC()
	first, second := qualityEvent("evaluation-a", "human", "v1", new(true)), qualityEvent("evaluation-b", "human", "v1", new(false))
	first.EvidenceID, second.EvidenceID = "evidence-a", "evidence-b"
	first.Evaluation.K, second.Evaluation.K = 5, 8
	metrics := Summarize([]Event{retrievalEvent("retrieval-a", "evidence-a", now), retrievalEvent("retrieval-b", "evidence-b", now), first, second})
	if metrics.EvaluationCoverage.Numerator != 2 || metrics.EvaluationCoverage.Denominator != 2 || metrics.EvaluationCoverage.Value == nil || *metrics.EvaluationCoverage.Value != 1 {
		t.Fatalf("mixed K hid completed assessments: %+v", metrics.EvaluationCoverage)
	}
	if metrics.Recall.Value != nil || metrics.Precision.Value != nil || metrics.AnswerAccuracy.Value != nil {
		t.Fatalf("incompatible score definitions were merged: %+v", metrics)
	}
}

func TestQualityRatiosWeightDocumentCountsAcrossRetrievalWindows(t *testing.T) {
	now := time.Now().UTC()
	one, nine := 1, 9
	first, second := qualityEvent("evaluation-a", "human", "v1", nil), qualityEvent("evaluation-b", "human", "v1", nil)
	first.EvidenceID, second.EvidenceID = "evidence-a", "evidence-b"
	first.Evaluation.RelevantTotal, first.Evaluation.RetrievedJudged = &one, 1
	second.Evaluation.RelevantTotal, second.Evaluation.RetrievedJudged, second.Evaluation.RelevantRetrieved = &nine, 9, 0
	metrics := Summarize([]Event{retrievalEvent("retrieval-a", "evidence-a", now), retrievalEvent("retrieval-b", "evidence-b", now.Add(time.Hour)), first, second})
	for _, ratio := range []Ratio{metrics.Recall, metrics.Precision} {
		if ratio.Numerator != 1 || ratio.Denominator != 10 || ratio.Value == nil || *ratio.Value != 0.1 {
			t.Fatalf("1/1 and 0/9 must aggregate to 1/10: %+v", ratio)
		}
	}
}

func TestExplicitEmptyRelevanceSetCountsAsAssessmentWithoutInventingScores(t *testing.T) {
	now := time.Now().UTC()
	zero := 0
	retrieval := retrievalEvent("retrieval", "evidence", now)
	retrieval.Hits = []Hit{}
	evaluation := qualityEvent("evaluation", "human", "v1", nil)
	evaluation.EvidenceID = "evidence"
	evaluation.Evaluation.RelevantTotal, evaluation.Evaluation.RelevantRetrieved, evaluation.Evaluation.RetrievedJudged = &zero, 0, 0
	metrics := Summarize([]Event{retrieval, evaluation})
	if metrics.EvaluationCoverage.Numerator != 1 || metrics.EvaluationCoverage.Denominator != 1 || metrics.EvaluationCoverage.Value == nil || *metrics.EvaluationCoverage.Value != 1 {
		t.Fatalf("explicit empty judgment was treated as missing: %+v", metrics.EvaluationCoverage)
	}
	if metrics.Recall.Value != nil || metrics.Precision.Value != nil || metrics.AnswerAccuracy.Value != nil {
		t.Fatalf("empty judgment invented quality scores: %+v", metrics)
	}
}
