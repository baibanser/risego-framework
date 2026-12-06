// Command docapi 校验 docs/coverage-matrix.md 里标注的 API 是否真的存在。
//
//	go run ./tools/docapi       # 有不一致时退出码 1
//
// 为什么需要它：审计 v1 指出过一个真问题——「按能力清单开发、而非按需求
// 矩阵验收」。具体表现是覆盖矩阵里 ❌ 的项其实早就实现了，或 ✅ 的项
// 被后来的重构删掉，两种失真都会误导外面的人。
//
// 本工具做单向校验：矩阵里标 ✅ 的行，其「RiseGo」列中出现的方法名
// 必须能在源码里找到同名导出符号。反向（标 ❌ 但其实实现了）无法
// 可靠自动判断——列名与 API 名不一定同名——所以只在有明确方法名的行做检查。
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// 需要扫描的目录（跳过测试、示例、生成代码）。
var skipDirs = map[string]bool{
	"examples": true, "spikes": true, "bin": true,
	"scaffold": true, "docs": true, "scripts": true,
}

func main() {
	root, err := os.Getwd()
	if err != nil {
		fatal(err)
	}

	matrixPath := filepath.Join(root, "docs", "coverage-matrix.md")
	src, err := os.ReadFile(matrixPath)
	if err != nil {
		fatal(fmt.Errorf("读取 %s 失败: %w", matrixPath, err))
	}

	symbols, err := collectSymbols(root)
	if err != nil {
		fatal(err)
	}

	var problems []string

	for i, line := range strings.Split(string(src), "\n") {
		lineNo := i + 1
		trimmed := strings.TrimSpace(line)

		// 只看表格行
		if !strings.HasPrefix(trimmed, "|") {
			continue
		}
		if !strings.Contains(line, "✅") {
			continue
		}

		cells := splitRow(trimmed)
		if len(cells) < 3 {
			continue
		}

		// 第三列是 RiseGo 的 API 说明
		apiCell := cells[2]

		for _, ident := range extractIdents(apiCell) {
			if !symbols[ident] {
				problems = append(problems,
					fmt.Sprintf("docs/coverage-matrix.md:%d  标 ✅ 但源码中没有 %q\n    %s",
						lineNo, ident, strings.TrimSpace(cells[0])))
			}
		}
	}

	if len(problems) > 0 {
		fmt.Printf("发现 %d 处文档与代码不一致：\n\n", len(problems))
		for _, p := range problems {
			fmt.Println(p)
			fmt.Println()
		}
		os.Exit(1)
	}

	fmt.Println("覆盖矩阵与源码一致")
}

// extractIdents 从单元格里取出「必须存在」的 API 名。
//
// 只认两种形态，其余一律不算——覆盖面窄但零误报，比宽而吵好：
//
//  1. 方法调用：带点或带括号的，如 `u.ToMap()`、`.Scope(...)`、`WithCount("posts")`
//  2. 大写开头的类型/函数名：如 `Collection`、`Paginate`
//
// 明确排除：
//   - 用户实现的约定方法名（`TableName`、`GetXxxAttr`、`SearchXxx`）——
//     它们是「你要写的方法」，框架里当然没有
//   - 标签取值（`tag` `array` `datetime`）
//   - 小写短语（`db`、`orm` 这类包名，以及 L0/L1 等级）
func extractIdents(cell string) []string {
	var out []string
	seen := make(map[string]bool)

	re := regexp.MustCompile("`([^`]+)`")
	for _, m := range re.FindAllStringSubmatch(cell, -1) {
		raw := m[1]

		for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
			return r == '.' || r == ' ' || r == '(' || r == ')' || r == ',' || r == '/' || r == '|' || r == '=' || r == '"'
		}) {
			part = strings.TrimSpace(part)
			if part == "" || seen[part] || !isIdent(part) {
				continue
			}

			// 只认大写开头：Go 的公开 API 必然大写开头。
			// 参数名（all/value/cur/size）与包变量（app）都是小写，
			// 靠这一条就全排除了。
			if part[0] < 'A' || part[0] > 'Z' {
				continue
			}
			if len(part) < 3 {
				continue
			}
			// 用户实现的约定方法：矩阵里写的是「你要提供什么」，
			// 不是框架的 API
			if userDefinedConvention(part) {
				continue
			}
			seen[part] = true
			out = append(out, part)
		}
	}
	sort.Strings(out)
	return out
}

// userDefinedConvention 判断是否是「不该检查」的名字。
//
// 两类：
//  1. 用户实现的约定方法（TableName、GetXxxAttr）——框架当然没有
//  2. 文档里的示例名（UserInfo 演示驼峰转下划线）——不是 API
func userDefinedConvention(name string) bool {
	switch name {
	case "TableName", "BeforeInsert", "BeforeUpdate", "BeforeDelete",
		"BeforeWrite", "AfterInsert", "AfterUpdate", "AfterDelete",
		"GetNicknameAttr", "SetPasswordAttr", "Timestamps",
		// 模型作者声明的全局范围方法：与 TableName 同类——矩阵里
		// 写的是「你要提供什么」，框架只提供 WithoutGlobalScopes
		"GlobalScopes",
		"UserInfo", "UserName", "PostTitle":
		return true
	}
	// Xxx 占位形式（GetXxxAttr / SearchXxx / ScopeXxx）
	if strings.Contains(name, "Xxx") || strings.Contains(name, "xxx") {
		return true
	}
	return false
}

// isIdent 判断是否是合法标识符。
func isIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '_':
		case r >= '0' && r <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}

// splitRow 切分 markdown 表格行（忽略转义的竖线）。
func splitRow(line string) []string {
	line = strings.Trim(line, "|")

	var cells []string
	var cur strings.Builder

	for i := 0; i < len(line); i++ {
		c := line[i]
		if c == '\\' && i+1 < len(line) && line[i+1] == '|' {
			cur.WriteByte('|')
			i++
			continue
		}
		if c == '|' {
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
	}
	cells = append(cells, strings.TrimSpace(cur.String()))
	return cells
}

// collectSymbols 收集源码里所有导出的函数名、方法名、类型名与常量名。
func collectSymbols(root string) (map[string]bool, error) {
	out := make(map[string]bool)
	fset := token.NewFileSet()

	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			base := info.Name()
			if base == ".git" || base == "node_modules" || skipDirs[base] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}

		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			// 解析失败不阻塞检查——门禁应该只报「确实不存在」，
			// 语法错误由 go build 负责报。
			return nil
		}

		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Name.IsExported() {
					out[d.Name.Name] = true
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						if s.Name.IsExported() {
							out[s.Name.Name] = true
						}
					case *ast.ValueSpec:
						for _, n := range s.Names {
							if n.IsExported() {
								out[n.Name] = true
							}
						}
					}
				}
			}
		}
		return nil
	})

	// 包名也算：矩阵里会用 `orm`、`trace` 指代包
	if err == nil {
		for _, pkg := range []string{"orm", "db", "trace", "paginate", "log", "config"} {
			out[pkg] = true
		}
	}
	return out, err
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "docapi:", err)
	os.Exit(1)
}
