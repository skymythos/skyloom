package automation

import "time"

// Dashboard aggregates all Workspace runs created in [Since, GeneratedAt).
// ActiveRuns is the current backlog across all creation times.
type Dashboard struct {
	GeneratedAt          time.Time         `json:"generatedAt"`
	Since                time.Time         `json:"since"`
	Definitions          int               `json:"definitions"`
	PublishedDefinitions int               `json:"publishedDefinitions"`
	ActiveRuns           int               `json:"activeRuns"`
	Total                int               `json:"total"`
	Succeeded            int               `json:"succeeded"`
	Failed               int               `json:"failed"`
	Canceled             int               `json:"canceled"`
	Queued               int               `json:"queued"`
	Running              int               `json:"running"`
	Canceling            int               `json:"canceling"`
	AverageDurationMS    *float64          `json:"averageDurationMs"`
	Trend                []DashboardBucket `json:"trend"`
	RecentRuns           []Run             `json:"recentRuns"`
	RecentFailures       []Run             `json:"recentFailures"`
}

type DashboardBucket struct {
	Start     time.Time `json:"start"`
	Total     int       `json:"total"`
	Succeeded int       `json:"succeeded"`
	Failed    int       `json:"failed"`
}
