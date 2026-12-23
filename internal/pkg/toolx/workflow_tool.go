package toolx

import (
	"strconv"
	"strings"
)

const WorkflowToolPrefix = "workflow/"

func WorkflowToolCode(versionID int64) string {
	return WorkflowToolPrefix + strconv.FormatInt(versionID, 10)
}

func WorkflowToolVersionID(code string) int64 {
	suffix, ok := strings.CutPrefix(code, WorkflowToolPrefix)
	if !ok {
		return 0
	}
	id, err := strconv.ParseInt(suffix, 10, 64)
	if err != nil || id <= 0 || WorkflowToolCode(id) != code {
		return 0
	}
	return id
}

// These actions now enter through a bound Workflow or the conversation decision.
func IsRetiredSkillTool(code string) bool {
	switch NormalizeToolCodeAlias(code) {
	case GraphCreateTicketConfirm.Code, GraphHandoffConversation.Code:
		return true
	}
	return false
}
