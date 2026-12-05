
package runner

import (
	"runtime"
	"sort"
	"strings"
)

// parseEnvironmentBlock 解析多行 KEY=VALUE 环境变量。
//
// 支持：
// KEY=VALUE
// export KEY=VALUE
// set KEY=VALUE
// set "KEY=VALUE"
// KEY="VALUE"
// KEY='VALUE'
func parseEnvironmentBlock(raw string) map[string]string {
	result := make(map[string]string)

	// 去除 UTF-8 BOM。
	raw = strings.TrimPrefix(raw, "\uFEFF")

	// 统一换行符。
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")

	// 某些配置平台会把换行保存成字面量 \n。
	// 只有不存在真实换行时才进行转换。
	if !strings.Contains(raw, "\n") {
		raw = strings.ReplaceAll(raw, `\r\n`, "\n")
		raw = strings.ReplaceAll(raw, `\n`, "\n")
		raw = strings.ReplaceAll(raw, `\r`, "\n")
	}

	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)

		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		// 支持 export KEY=VALUE。
		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "export ") ||
			strings.HasPrefix(lower, "export\t") {
			line = strings.TrimSpace(line[len("export"):])
		}

		// 支持 Windows set KEY=VALUE 和 set "KEY=VALUE"。
		lower = strings.ToLower(line)
		if strings.HasPrefix(lower, "set ") ||
			strings.HasPrefix(lower, "set\t") {
			line = strings.TrimSpace(line[len("set"):])
		}

		// 处理 set "KEY=VALUE"。
		if len(line) >= 2 &&
			((line[0] == '"' && line[len(line)-1] == '"') ||
				(line[0] == '\'' && line[len(line)-1] == '\'')) {
			line = line[1 : len(line)-1]
		}

		index := strings.IndexByte(line, '=')
		if index <= 0 {
			continue
		}

		key := strings.TrimSpace(line[:index])
		value := strings.TrimSpace(line[index+1:])

		if key == "" {
			continue
		}

		// 环境变量名称不能包含空格或引号。
		if strings.ContainsAny(key, " \t\r\n\"'") {
			continue
		}

		// 去掉值两侧成对的引号。
		if len(value) >= 2 {
			if (value[0] == '"' && value[len(value)-1] == '"') ||
				(value[0] == '\'' && value[len(value)-1] == '\'') {
				value = value[1 : len(value)-1]
			}
		}

		result[key] = value
	}

	return result
}

// expandEnvironmentPlaceholders 兼容旧脚本变量替换。
//
// Linux:
//   ${KEY}
//
// Windows CMD:
//   ${KEY}
//   %KEY%
//
// 使用 strings.NewReplacer 一次性替换，避免变量值再次被递归替换。
func expandEnvironmentPlaceholders(script string, envMap map[string]string) string {
	if script == "" || len(envMap) == 0 {
		return script
	}

	keys := make([]string, 0, len(envMap))
	for key := range envMap {
		if key != "" {
			keys = append(keys, key)
		}
	}

	// 固定替换顺序，保证结果可预测。
	sort.Strings(keys)

	pairs := make([]string, 0, len(keys)*4)

	for _, key := range keys {
		value := envMap[key]

		pairs = append(pairs, "${"+key+"}", value)

		if runtime.GOOS == "windows" {
			pairs = append(pairs, "%"+key+"%", value)
		}
	}

	if len(pairs) == 0 {
		return script
	}

	return strings.NewReplacer(pairs...).Replace(script)
}
