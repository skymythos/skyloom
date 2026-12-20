package automation

import "regexp"

var currentRunID = regexp.MustCompile(`^automation-[a-f0-9]{32}$`)

// MatchRunID 只接受当前Automation运行身份。
func MatchRunID(id string) bool {
	return currentRunID.MatchString(id)
}
