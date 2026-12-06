// Package modelgen 把表结构转换成 Go 模型源码。
//
// 与 schemainspect 分开的理由：类型映射与命名规则是最容易出错、
// 也最需要单独测试的部分——它不该依赖一个正在运行的数据库。
package modelgen

import (
	"bytes"
	"fmt"
	"go/format"
	"sort"
	"strings"

	"github.com/baibanser/risego-framework/internal/schemainspect"
)

// Options 控制生成行为。
type Options struct {
	// Package 是生成文件的包名，默认 model。
	Package string
	// FrameworkPath 是框架的 module 路径，用于 import。
	FrameworkPath string
}

// File 是一个待写入的文件。
type File struct {
	Path    string
	Content []byte
}

// 需要保持全大写或全小写的常见缩写。
var initialisms = map[string]bool{
	"id": true, "url": true, "uri": true, "api": true, "http": true, "https": true,
	"json": true, "xml": true, "html": true, "sql": true, "uuid": true, "ip": true,
	"tcp": true, "udp": true, "tls": true, "ssl": true, "dns": true, "os": true,
	"db": true, "cpu": true, "ttl": true, "acl": true, "jwt": true, "sms": true,
}

// GoName 把数据库命名（snake_case）转成导出名。
//
//	user_id   → UserID
//	created_at→ CreatedAt
//	api_key   → APIKey
//	status    → Status
func GoName(s string) string {
	parts := strings.Split(s, "_")
	var b strings.Builder

	for _, p := range parts {
		if p == "" {
			continue
		}
		if initialisms[strings.ToLower(p)] {
			b.WriteString(strings.ToUpper(p))
			continue
		}
		b.WriteString(strings.ToUpper(p[:1]))
		b.WriteString(p[1:])
	}
	return b.String()
}

// Singular 把表名推测成单数（只处理最常见的几种形态）。
//
//	users       → user
//	categories  → category
//	addresses   → address
//	status      → status     （以 us 结尾，不动）
func Singular(table string) string {
	switch {
	case strings.HasSuffix(table, "ies") && len(table) > 3:
		return table[:len(table)-3] + "y"
	case strings.HasSuffix(table, "sses"), strings.HasSuffix(table, "shes"),
		strings.HasSuffix(table, "ches"), strings.HasSuffix(table, "xes"),
		strings.HasSuffix(table, "zes"):
		return table[:len(table)-2]
	case strings.HasSuffix(table, "s") && len(table) > 1:
		prev := table[len(table)-2]
		// status / bus / analysis 这类词尾的 s 不是复数标记
		if prev == 's' || prev == 'u' || prev == 'i' {
			return table
		}
		return table[:len(table)-1]
	}
	return table
}

// Plural 把类型名复数化，用于 hasMany 的方法名与关联名。
//
//	Comment   → Comments
//	Category  → Categories
//	Status    → Statuses
func Plural(name string) string {
	if name == "" {
		return name
	}

	switch {
	case strings.HasSuffix(name, "y") && len(name) > 1 && !isVowel(name[len(name)-2]):
		return name[:len(name)-1] + "ies"
	case strings.HasSuffix(name, "s"), strings.HasSuffix(name, "x"), strings.HasSuffix(name, "z"),
		strings.HasSuffix(name, "ch"), strings.HasSuffix(name, "sh"):
		return name + "es"
	}
	return name + "s"
}

func isVowel(b byte) bool {
	switch b {
	case 'a', 'e', 'i', 'o', 'u', 'A', 'E', 'I', 'O', 'U':
		return true
	}
	return false
}

// reservedMethods 是 orm.Base 已占用的方法名。
//
// 生成关联方法前必须检查：表叫 relation、save、attr 时，
// belongsTo 方法名会撞上 Base 的同名方法，用户看到的是编译错误。
var reservedMethods = map[string]bool{
	"Attr": true, "SetAttr": true, "ToMap": true, "Save": true, "Delete": true,
	"Restore": true, "Trashed": true, "Exists": true, "Count": true,
	"Relation": true, "Hidden": true, "Visible": true, "Append": true,
	"OrmConn": true, "TableName": true,
}

// goType 把 PostgreSQL 类型映射成 Go 类型。
//
// 返回的 cast 非空时表示该列需要 orm 的类型转换（tag cast:"..."）。
func goType(col schemainspect.Column) (typ, cast, note string) {
	switch col.UDT {
	case "int2", "int4":
		return "int", "", ""
	case "int8":
		return "int64", "", ""
	case "float4":
		return "float32", "", ""
	case "float8":
		return "float64", "", ""
	case "numeric", "money":
		// 金额用浮点会丢精度，这里只保证能读写；要精确请换 decimal 库或存整数分
		return "float64", "", "numeric 用 float64 会丢精度，金额建议存整数分"
	case "bool":
		return "bool", "", ""
	case "varchar", "bpchar", "text", "name", "citext":
		return "string", "", ""
	case "uuid", "inet", "cidr", "macaddr", "macaddr8":
		return "string", "", ""
	case "json", "jsonb":
		return "map[string]any", "json", ""
	case "timestamp", "timestamptz", "date":
		return "time.Time", "", ""
	case "time", "timetz":
		// 纯时间没有日期，与 time.Time 语义不合，保持字符串
		return "string", "", "time 类型保留为字符串"
	case "bytea":
		return "[]byte", "", ""
	case "_text", "_varchar":
		return "[]string", "", ""
	}

	if strings.HasPrefix(col.UDT, "_") {
		return "any", "", "数组类型未能确定元素类型，请手工指定（如 []int64）"
	}
	return "any", "", fmt.Sprintf("未知类型 %s，请手工指定", col.UDT)
}

// Tag 组装结构体 tag。
func Tag(col schemainspect.Column) string {
	var parts []string
	parts = append(parts, fmt.Sprintf(`db:%q`, col.Name))
	if col.PK {
		parts = append(parts, `pk:"true"`)
	}
	if _, cast, _ := goType(col); cast != "" {
		parts = append(parts, fmt.Sprintf(`cast:%q`, cast))
	}
	return "`" + strings.Join(parts, " ") + "`"
}

// FieldType 返回字段的 Go 类型，可空列用指针表达。
//
// 只对「零值有歧义」的类型加指针：字符串的空串、数字的 0、时间的零值
// 都无法与「数据库里是 NULL」区分。map / slice / []byte 的 nil 本身
// 就表达了空，不需要再加一层。
func FieldType(col schemainspect.Column) string {
	typ, _, _ := goType(col)
	if !col.Nullable || col.PK {
		return typ
	}
	switch typ {
	case "string", "int", "int64", "float32", "float64", "bool", "time.Time":
		return "*" + typ
	}
	return typ
}

// isSoftDelete 判断该列是否应交给 orm.SoftDeletes 处理。
func isSoftDelete(col schemainspect.Column) bool {
	return (col.Name == "deleted_at" || col.Name == "delete_time") && !col.PK
}

// isTimestamp 判断是否自动时间戳列（由字段名约定识别，无需特殊处理）。
func isTimestamp(col schemainspect.Column) bool {
	if col.Name != "created_at" && col.Name != "updated_at" &&
		col.Name != "create_time" && col.Name != "update_time" {
		return false
	}
	return col.UDT == "timestamp" || col.UDT == "timestamptz" || col.UDT == "int8" || col.UDT == "int4"
}

// Generate 为每张表生成一个文件。
func Generate(s *schemainspect.Schema, opts Options) ([]File, error) {
	if opts.Package == "" {
		opts.Package = "model"
	}
	if opts.FrameworkPath == "" {
		opts.FrameworkPath = "github.com/baibanser/risego-framework"
	}

	// 表名 → 类型名，供关联引用
	typeOf := map[string]string{}
	for _, t := range s.Tables {
		typeOf[t.Name] = GoName(Singular(t.Name))
	}

	// 反向索引：哪些表通过外键指向当前表（用于生成 hasMany）。
	incoming := map[string][]schemainspect.ForeignKey{}
	// 同一对表之间有多条外键时，hasMany 的方法名会冲突（author_id / editor_id 都是 Users）
	pairs := map[string]int{}
	for _, fk := range s.FKs {
		incoming[fk.ToTable] = append(incoming[fk.ToTable], fk)
		pairs[fk.FromTable+"->"+fk.ToTable]++
	}

	var files []File
	for _, t := range s.Tables {
		if schemainspect.IsSystemTable(t.Name) {
			continue
		}
		body, err := generateTable(s, t, typeOf, incoming[t.Name], pairs, opts)
		if err != nil {
			return nil, fmt.Errorf("modelgen: 生成 %s 失败: %w", t.Name, err)
		}
		files = append(files, File{Path: t.Name + ".go", Content: body})
	}

	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

func generateTable(
	s *schemainspect.Schema,
	t schemainspect.Table,
	typeOf map[string]string,
	incoming []schemainspect.ForeignKey,
	pairs map[string]int,
	opts Options,
) ([]byte, error) {
	var b bytes.Buffer

	typeName := typeOf[t.Name]
	hasSoft := false
	for _, c := range t.Columns {
		if isSoftDelete(c) {
			hasSoft = true
		}
	}

	// 文件头
	b.WriteString("// Code generated by rise db:inspect.\n")
	b.WriteString("// 可以直接修改：补关联、加获取器/校验，重跑只会覆盖未改动的文件。\n\n")
	fmt.Fprintf(&b, "package %s\n\n", opts.Package)

	// 判断需要哪些 import
	needTime := false
	for _, c := range t.Columns {
		if strings.Contains(FieldType(c), "time.Time") {
			needTime = true
		}
	}

	b.WriteString("import (\n")
	if needTime {
		b.WriteString("\t\"time\"\n\n")
	}
	fmt.Fprintf(&b, "\t%q\n", opts.FrameworkPath+"/orm")
	b.WriteString(")\n\n")

	// 类型注释
	if t.Comment != "" {
		fmt.Fprintf(&b, "// %s %s\n", typeName, t.Comment)
	} else {
		fmt.Fprintf(&b, "// %s 对应表 %s。\n", typeName, t.Name)
	}
	fmt.Fprintf(&b, "type %s struct {\n", typeName)
	b.WriteString("\torm.Base\n")
	if hasSoft {
		b.WriteString("\torm.SoftDeletes\n")
	}
	b.WriteString("\n")

	for _, c := range t.Columns {
		if isSoftDelete(c) {
			continue // 由 orm.SoftDeletes 提供
		}

		name := GoName(c.Name)
		typ := FieldType(c)
		_, _, note := goType(c)

		// 字段注释：列注释 + 可空 + 需要人工确认的类型
		var cmt []string
		if c.Comment != "" {
			cmt = append(cmt, c.Comment)
		}
		if c.Nullable && !c.PK {
			cmt = append(cmt, "nullable")
		}
		if note != "" {
			cmt = append(cmt, note)
		}
		if len(cmt) > 0 {
			fmt.Fprintf(&b, "\t// %s\n", strings.Join(cmt, " · "))
		}

		fmt.Fprintf(&b, "\t%-14s %-16s %s\n", name, typ, Tag(c))
	}
	b.WriteString("}\n")

	// 表名覆盖：只有推断对不上时才生成
	if snakeOf(typeName) != t.Name {
		fmt.Fprintf(&b, "\n// TableName 显式声明表名（类型名 %s 推断出来是 %q）。\n", typeName, snakeOf(typeName))
		fmt.Fprintf(&b, "func (%s) TableName() string { return %q }\n", typeName, t.Name)
	}

	// 外键 → belongsTo
	for _, fk := range s.ForeignKeysOf(t.Name) {
		method, ok := belongsToMethod(fk, typeOf)
		if !ok {
			continue
		}
		target := typeOf[fk.ToTable]
		fmt.Fprintf(&b, "\n// %s 从属关联：%s.%s → %s.%s。\n",
			method, fk.FromTable, fk.FromColumn, fk.ToTable, fk.ToColumn)
		fmt.Fprintf(&b, "func (m *%s) %s() *orm.BelongsTo[%s] {\n", typeName, method, target)
		fmt.Fprintf(&b, "\treturn orm.BelongsToOf[%s](m, %q, %q, %q)\n",
			target, lowerFirst(method), fk.FromColumn, fk.ToColumn)
		b.WriteString("}\n")
	}

	// 外键 → hasMany（从被引用方看）
	for _, fk := range incoming {
		childType, ok := typeOf[fk.FromTable]
		if !ok {
			continue
		}

		if pairs[fk.FromTable+"->"+t.Name] > 1 {
			fmt.Fprintf(&b, "\n// %s 有多条外键指向 %s，关联方法名需要手工指定：\n", fk.FromTable, t.Name)
			fmt.Fprintf(&b, "//   func (m *%s) Xxx() *orm.HasMany[%s] {\n", typeName, childType)
			fmt.Fprintf(&b, "//       return orm.HasManyOf[%s](m, \"xxx\", %q, %q)\n", childType, fk.FromColumn, fk.ToColumn)
			b.WriteString("//   }\n")
			continue
		}

		method := Plural(childType)
		if reservedMethods[method] {
			fmt.Fprintf(&b, "\n// 注意：%s 与 orm.Base 的方法重名，关联请手工命名：\n", method)
			fmt.Fprintf(&b, "//   orm.HasManyOf[%s](m, \"xxx\", %q, %q)\n", childType, fk.FromColumn, fk.ToColumn)
			continue
		}

		fmt.Fprintf(&b, "\n// %s 一对多：%s.%s → %s.%s。\n",
			method, fk.FromTable, fk.FromColumn, t.Name, fk.ToColumn)
		fmt.Fprintf(&b, "func (m *%s) %s() *orm.HasMany[%s] {\n", typeName, method, childType)
		fmt.Fprintf(&b, "\treturn orm.HasManyOf[%s](m, %q, %q, %q)\n",
			childType, snakeOf(method), fk.FromColumn, fk.ToColumn)
		b.WriteString("}\n")
	}

	return format.Source(b.Bytes())
}

// belongsToMethod 由外键列名推断方法名，并校验目标表确实存在。
//
//	author_id → Author      （指向 users 表也允许：列名比表名更能表达语义）
//	user_id   → User
func belongsToMethod(fk schemainspect.ForeignKey, typeOf map[string]string) (string, bool) {
	if _, ok := typeOf[fk.ToTable]; !ok {
		return "", false
	}
	if !strings.HasSuffix(fk.FromColumn, "_id") {
		return "", false
	}

	base := strings.TrimSuffix(fk.FromColumn, "_id")
	if base == "" {
		return "", false
	}
	return GoName(base), true
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	// 保持缩写完整：URL → url，User → user
	if n := leadingUpper(s); n > 1 {
		return strings.ToLower(s[:n-1]) + s[n-1:]
	}
	return strings.ToLower(s[:1]) + s[1:]
}

func leadingUpper(s string) int {
	n := 0
	for n < len(s) && s[n] >= 'A' && s[n] <= 'Z' {
		n++
	}
	return n
}

// Snake 把导出名转回 snake_case，用于从类型名推表名。
//
//	User       → user
//	UserProfile→ user_profile
//
// 注意：缩写会被拆开（UserID → user_i_d），所以它适合「类型名 → 表名」，
// 不适合反向还原原始列名。列名一律从数据库读，不靠猜。
func Snake(s string) string { return snakeOf(s) }

// snakeOf 把导出名转回 snake_case，用于判断表名是否需要显式声明。
func snakeOf(s string) string {
	var b strings.Builder
	for i, r := range s {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				b.WriteByte('_')
			}
			b.WriteRune(r - 'A' + 'a')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
