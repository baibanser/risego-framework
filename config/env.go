package config

import (
	"os"
	"strings"
)

// LoadEnvFile 读取 .env 并写入进程环境变量（已存在的变量不覆盖）。
//
// 与 ThinkPHP 的行为一致：.env 是「最低优先级」的覆盖源，
// 真实环境变量永远优先，便于容器/CI 注入。
func LoadEnvFile(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	for _, line := range strings.Split(string(raw), "\n") {
		key, val, ok := parseEnvLine(line)
		if !ok {
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		if err := os.Setenv(key, val); err != nil {
			return err
		}
	}
	return nil
}

func parseEnvLine(line string) (key, val string, ok bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false
	}
	line = strings.TrimPrefix(line, "export ")

	i := strings.IndexByte(line, '=')
	if i <= 0 {
		return "", "", false
	}

	key = strings.TrimSpace(line[:i])
	val = strings.TrimSpace(line[i+1:])

	// 去掉行内注释（仅当值未加引号时）
	if !strings.HasPrefix(val, `"`) && !strings.HasPrefix(val, "'") {
		if j := strings.Index(val, " #"); j >= 0 {
			val = strings.TrimSpace(val[:j])
		}
	}

	val = strings.Trim(val, `"'`)
	return key, val, true
}
