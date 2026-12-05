package orm

import (
	"reflect"
	"strings"
	"sync"
	"unicode"
)

// fieldMeta 是结构体字段到表字段的映射。
type fieldMeta struct {
	Column string // 表字段名
	Index  int    // 结构体字段序号
	Name   string // Go 字段名
	PK     bool
}

// meta 是每个模型类型构建一次的元数据，运行期只查表、不再反射分析。
type meta struct {
	Table     string
	PK        string
	PKIndex   int
	Fields    []fieldMeta
	ColIndex  map[string]int // 列名 → Fields 下标
	BaseIndex int            // 嵌入 Base 的字段序号，-1 表示未嵌入
}

var metaCache sync.Map // reflect.Type → *meta

var baseType = reflect.TypeOf(Base{})

// metaOf 返回类型的元数据（带缓存）。
func metaOf(t reflect.Type) *meta {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if v, ok := metaCache.Load(t); ok {
		return v.(*meta)
	}
	m := buildMeta(t)
	metaCache.Store(t, m)
	return m
}

func buildMeta(t reflect.Type) *meta {
	m := &meta{
		Table:     snake(t.Name()),
		PK:        "id",
		PKIndex:   -1,
		ColIndex:  map[string]int{},
		BaseIndex: -1,
	}

	for i := range t.NumField() {
		f := t.Field(i)
		if f.Type == baseType {
			m.BaseIndex = i
			continue
		}
		if f.PkgPath != "" { // 未导出字段
			continue
		}
		col := f.Tag.Get("db")
		if col == "-" {
			continue
		}
		if col == "" {
			col = snake(f.Name)
		}

		fm := fieldMeta{Column: col, Index: i, Name: f.Name}

		if pk := f.Tag.Get("pk"); pk == "true" || pk == "1" {
			fm.PK = true
			m.PK = col
			m.PKIndex = i
		}

		m.ColIndex[col] = len(m.Fields)
		m.Fields = append(m.Fields, fm)
	}

	// 没有显式标注时，约定主键为 id
	if m.PKIndex < 0 {
		for _, f := range m.Fields {
			if f.Column == "id" {
				m.PK = f.Column
				m.PKIndex = f.Index
				break
			}
		}
	}
	return m
}

// snake 把 Go 命名转成表字段命名。
//
//	UserProfile → user_profile
//	UserID      → user_id
func snake(s string) string {
	if s == "" {
		return ""
	}
	runes := []rune(s)
	var b strings.Builder
	b.Grow(len(s) + 4)

	for i, r := range runes {
		if !unicode.IsUpper(r) {
			b.WriteRune(r)
			continue
		}
		if i > 0 {
			prev := runes[i-1]
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
				b.WriteByte('_')
			}
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}
