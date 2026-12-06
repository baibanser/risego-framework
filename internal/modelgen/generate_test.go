package modelgen_test

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/baibanser/risego-framework/internal/modelgen"
	"github.com/baibanser/risego-framework/internal/schemainspect"
)

func TestGoName(t *testing.T) {
	cases := map[string]string{
		"id":           "ID",
		"user_id":      "UserID",
		"created_at":   "CreatedAt",
		"api_key":      "APIKey",
		"url":          "URL",
		"status":       "Status",
		"parent_id":    "ParentID",
		"html":         "HTML",
		"plain":        "Plain",
		"a_b_c":        "ABC",
		"is_published": "IsPublished",
	}

	for in, want := range cases {
		if got := modelgen.GoName(in); got != want {
			t.Errorf("GoName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSingular(t *testing.T) {
	cases := map[string]string{
		"users":      "user",
		"posts":      "post",
		"categories": "category",
		"addresses":  "address",
		"status":     "status", // 词尾的 s 不是复数
		"bus":        "bus",
		"data":       "data",
		"news":       "new", // 不可数名词会误判，用户改名即可（TableName 已固定）
	}

	for in, want := range cases {
		if got := modelgen.Singular(in); got != want {
			t.Errorf("Singular(%q) = %q, want %q", in, got, want)
		}
	}
}

func col(name, udt string, nullable bool, pk bool) schemainspect.Column {
	return schemainspect.Column{Name: name, UDT: udt, Nullable: nullable, PK: pk}
}

func TestFieldType(t *testing.T) {
	cases := []struct {
		name string
		col  schemainspect.Column
		want string
	}{
		{"主键不加指针", col("id", "int8", false, true), "int64"},
		{"非空字符串", col("title", "varchar", false, false), "string"},
		{"可空字符串加指针", col("subtitle", "varchar", true, false), "*string"},
		{"可空整数加指针", col("score", "int4", true, false), "*int"},
		{"可空时间加指针", col("published_at", "timestamptz", true, false), "*time.Time"},
		{"非空时间", col("created_at", "timestamptz", false, false), "time.Time"},
		{"jsonb 不加指针", col("meta", "jsonb", true, false), "map[string]any"},
		{"bytea 不加指针", col("blob", "bytea", true, false), "[]byte"},
		{"数组", col("tags", "_text", true, false), "[]string"},
		{"未知类型", col("ip_range", "int4range", false, false), "any"},
	}

	for _, c := range cases {
		if got := modelgen.FieldType(c.col); got != c.want {
			t.Errorf("%s: FieldType = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestTag(t *testing.T) {
	got := modelgen.Tag(col("meta", "jsonb", true, false))
	if !strings.Contains(got, `db:"meta"`) || !strings.Contains(got, `cast:"json"`) {
		t.Fatalf("jsonb 应带 cast 标签: %s", got)
	}

	pk := modelgen.Tag(col("id", "int8", false, true))
	if !strings.Contains(pk, `pk:"true"`) {
		t.Fatalf("主键应带 pk 标签: %s", pk)
	}

	plain := modelgen.Tag(col("title", "varchar", false, false))
	if strings.Contains(plain, "cast") || strings.Contains(plain, "pk") {
		t.Fatalf("普通列不应有额外标签: %s", plain)
	}
}

// 生成结果必须是合法 Go 代码——否则用户拿到手就是编译错误。
func TestGenerateProducesValidGo(t *testing.T) {
	schema := &schemainspect.Schema{
		Tables: []schemainspect.Table{
			{
				Name:    "users",
				Comment: "用户表",
				Columns: []schemainspect.Column{
					col("id", "int8", false, true),
					col("name", "varchar", false, false),
					col("nickname", "varchar", true, false),
					col("meta", "jsonb", true, false),
					col("created_at", "timestamptz", false, false),
					col("updated_at", "timestamptz", false, false),
					col("deleted_at", "timestamptz", true, false),
				},
			},
			{
				Name: "posts",
				Columns: []schemainspect.Column{
					col("id", "int8", false, true),
					col("author_id", "int8", false, false),
					col("title", "varchar", false, false),
					col("published_at", "timestamptz", true, false),
				},
			},
		},
		FKs: []schemainspect.ForeignKey{
			{FromTable: "posts", FromColumn: "author_id", ToTable: "users", ToColumn: "id"},
		},
	}

	files, err := modelgen.Generate(schema, modelgen.Options{Package: "model"})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("应生成 2 个文件，实际 %d", len(files))
	}

	fset := token.NewFileSet()
	for _, f := range files {
		if _, err := parser.ParseFile(fset, f.Path, f.Content, parser.ParseComments); err != nil {
			t.Fatalf("%s 不是合法 Go 代码: %v\n%s", f.Path, err, f.Content)
		}
	}

	users := string(files[1].Content) // posts.go 排在前
	posts := string(files[0].Content)

	if !strings.Contains(users, "type User struct") {
		t.Fatalf("类型名应单数化:\n%s", users)
	}
	if !strings.Contains(users, "orm.SoftDeletes") {
		t.Fatalf("有 deleted_at 应嵌入 SoftDeletes:\n%s", users)
	}
	if strings.Contains(users, "DeletedAt *time.Time") {
		t.Fatalf("deleted_at 不应重复生成字段:\n%s", users)
	}
	if !strings.Contains(users, `func (User) TableName() string { return "users" }`) {
		t.Fatalf("类型名与表名不一致时应生成 TableName:\n%s", users)
	}
	if !strings.Contains(users, "*string") {
		t.Fatalf("可空列应为指针:\n%s", users)
	}

	if !strings.Contains(posts, "func (m *Post) Author() *orm.BelongsTo[User]") {
		t.Fatalf("外键应生成 belongsTo:\n%s", posts)
	}
	if !strings.Contains(posts, `"author", "author_id", "id"`) {
		t.Fatalf("belongsTo 参数不符:\n%s", posts)
	}
}

// 表名与类型名一致时不生成 TableName（TP 风格的单数表名）。
func TestNoTableNameWhenMatch(t *testing.T) {
	schema := &schemainspect.Schema{
		Tables: []schemainspect.Table{{
			Name: "post",
			Columns: []schemainspect.Column{
				col("id", "int8", false, true),
			},
		}},
	}

	files, err := modelgen.Generate(schema, modelgen.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(files[0].Content), "TableName") {
		t.Fatalf("表名一致时不应生成 TableName:\n%s", files[0].Content)
	}
}

// 外键指向不存在的表时跳过，不生成错误的关联。
func TestForeignKeyToMissingTable(t *testing.T) {
	schema := &schemainspect.Schema{
		Tables: []schemainspect.Table{{
			Name: "posts",
			Columns: []schemainspect.Column{
				col("id", "int8", false, true),
				col("tag_id", "int8", false, false),
			},
		}},
		FKs: []schemainspect.ForeignKey{
			{FromTable: "posts", FromColumn: "tag_id", ToTable: "tags", ToColumn: "id"},
		},
	}

	files, err := modelgen.Generate(schema, modelgen.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(files[0].Content), "orm.BelongsTo") {
		t.Fatalf("目标表不在本次扫描范围时不应生成关联:\n%s", files[0].Content)
	}
}
