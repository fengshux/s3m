package commands

import (
	"fmt"
	"strings"
)

const (
	outputFormatText  = "text"
	outputFormatName  = "name"
	outputFormatJSON  = "json"
	outputFormatJSONL = "jsonl"
)

func validateOutputFormat(command, format string, allowed ...string) error {
	for _, candidate := range allowed {
		if format == candidate {
			return nil
		}
	}
	return NewUsageError(fmt.Errorf("%s 不支持输出格式 %q（支持: %s）", command, format, strings.Join(allowed, ", ")))
}
