package dagrun

import (
	"errors"
	"fmt"
	"strings"
)

var resultSummaryHeadings = []string{
	"## 结果 / Outcome",
	"## 文件 / Files",
	"## 链接 / Links",
	"## 验证 / Verification",
	"## 风险与后续 / Risks and follow-ups",
}

func validateResultSummary(result string, artifacts []ArtifactSnapshot) error {
	sections := make(map[string][]string, len(resultSummaryHeadings))
	current := ""
	seenTitle := false
	nextHeading := 0
	for _, rawLine := range strings.Split(result, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "# Stage Summary" {
			if seenTitle {
				return errors.New("duplicate heading \"# Stage Summary\"")
			}
			seenTitle = true
			continue
		}
		matched := false
		for _, heading := range resultSummaryHeadings {
			if line != heading {
				continue
			}
			if _, exists := sections[heading]; exists {
				return fmt.Errorf("duplicate heading %q", heading)
			}
			if !seenTitle {
				return errors.New("missing heading \"# Stage Summary\"")
			}
			if nextHeading >= len(resultSummaryHeadings) || heading != resultSummaryHeadings[nextHeading] {
				return fmt.Errorf("heading %q is out of order", heading)
			}
			sections[heading] = nil
			current = heading
			nextHeading++
			matched = true
			break
		}
		if matched || current == "" || line == "" {
			continue
		}
		sections[current] = append(sections[current], line)
	}
	if !seenTitle {
		return errors.New("missing heading \"# Stage Summary\"")
	}
	for _, heading := range resultSummaryHeadings {
		if len(sections[heading]) == 0 {
			return fmt.Errorf("missing or empty heading %q", heading)
		}
	}
	files := strings.Join(sections["## 文件 / Files"], "\n")
	for _, artifact := range artifacts {
		if !strings.Contains(files, "`"+artifact.Path+"`") {
			return fmt.Errorf("Files section does not list artifact path %q", artifact.Path)
		}
	}
	links := strings.Join(sections["## 链接 / Links"], "\n")
	linksLower := strings.ToLower(links)
	if !strings.Contains(links, "无") && !strings.Contains(linksLower, "none") && !strings.Contains(links, "](") {
		return errors.New("Links section must contain a Markdown link or \"无 / None\"")
	}
	return nil
}
