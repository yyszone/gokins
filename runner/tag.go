package runner

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gokins/models"
)

var tagPlaceholderPattern = regexp.MustCompile(`\$\{([^{}]+)\}`)

// buildHistoryTags 在构建结束时生成展示用标题。正则日志只读取一次。
func buildHistoryTags(job models.Job, params, envMap map[string]string, logFile string, buildID int, status string, endedAt time.Time) string {
	needsLog := false
	for _, p := range job.Parameters {
		if strings.EqualFold(strings.TrimSpace(p.Type), "Tag") && strings.EqualFold(strings.TrimSpace(p.TagMode), "regex") && strings.TrimSpace(p.TagPattern) != "" {
			needsLog = true
			break
		}
	}

	var logContent string
	if needsLog {
		data, err := os.ReadFile(logFile)
		if err == nil {
			logContent = string(data)
		}
	}

	vars := make(map[string]string, len(envMap)+len(params)+4)
	for k, v := range envMap {
		vars[k] = v
	}
	for k, v := range params {
		if _, exists := vars[k]; !exists {
			vars[k] = v
		}
	}
	vars["BUILD_ID"] = strconv.Itoa(buildID)
	vars["JOB_NAME"] = job.JobName
	vars["BUILD_STATUS"] = status
	vars["BUILD_DATE"] = endedAt.Format("2006-01-02")

	var tags []string
	for _, p := range job.Parameters {
		if !strings.EqualFold(strings.TrimSpace(p.Type), "Tag") {
			continue
		}
		mode := strings.ToLower(strings.TrimSpace(p.TagMode))
		if mode == "" {
			mode = "fixed"
		}

		template := p.TagTemplate
		var value string
		switch mode {
		case "fixed":
			value = strings.TrimSpace(template)
		case "template":
			value = expandTagTemplate(template, vars)
		case "regex":
			pattern, err := regexp.Compile(p.TagPattern)
			if err != nil || logContent == "" {
				continue
			}
			match := pattern.FindStringSubmatch(logContent)
			if len(match) == 0 {
				continue
			}
			captureVars := make(map[string]string, len(vars)+len(match))
			for k, v := range vars {
				captureVars[k] = v
			}
			for i, name := range pattern.SubexpNames() {
				if i < len(match) && i > 0 {
					captureVars[strconv.Itoa(i)] = match[i]
					if name != "" {
						captureVars[name] = match[i]
					}
				}
			}
			if template == "" {
				value = match[0]
			} else {
				value = expandTagTemplate(template, captureVars)
			}
		default:
			continue
		}
		value = strings.TrimSpace(value)
		if value != "" {
			tags = append(tags, value)
		}
	}
	return strings.Join(tags, " · ")
}

func expandTagTemplate(template string, vars map[string]string) string {
	return tagPlaceholderPattern.ReplaceAllStringFunc(template, func(token string) string {
		parts := tagPlaceholderPattern.FindStringSubmatch(token)
		if len(parts) != 2 {
			return ""
		}
		return vars[parts[1]]
	})
}
