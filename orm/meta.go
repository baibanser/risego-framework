package orm

import (
	"reflect"
	"strings"
	"sync"
	"time"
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

	// 自动时间戳
	CreatedAt    string
	CreatedIndex int
	UpdatedAt    string
	UpdatedIndex int

	// 软删除
	SoftBaseIndex int    // 嵌入 SoftDeletes 的字段序号，-1 表示不支持软删除
	SoftDelete    string // 软删除列名
	SoftIndex     int    // 软删除字段序号
}

var metaCache sync.Map // reflect.Type → *meta

var (
	baseType    = reflect.TypeOf(Base{})
	softType    = reflect.TypeOf(SoftDeletes{})
	timeType    = reflect.TypeOf(time.Time{})
	timePtrType = reflect.TypeOf((*time.Time)(nil))
)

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
		Table:         snake(t.Name()),
		PK:            "id",
		PKIndex:       -1,
		ColIndex:      map[string]int{},
		BaseIndex:     -1,
		CreatedIndex:  -1,
		UpdatedIndex:  -1,
		SoftBaseIndex: -1,
		SoftIndex:     -1,
	}

	for i := range t.NumField() {
		f := t.Field(i)

		// 内嵌类型的处理
		switch f.Type {
		case baseType:
			m.BaseIndex = i
			continue
		case softType:
			m.SoftBaseIndex = i
			m.SoftIndex = i
			m.SoftDelete = "deleted_at"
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

		// 约定：CreatedAt / UpdatedAt 自动成为时间戳字段
		if f.Type == timeType || f.Type == timePtrType {
			switch f.Name {
			case "CreatedAt":
				m.CreatedAt = col
				m.CreatedIndex = i
			case "UpdatedAt":
				m.UpdatedAt = col
				m.UpdatedIndex = i
			}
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

// hasSoftDelete 报告该模型是否支持软删除。
func (m *meta) hasSoftDelete() bool { return m.SoftBaseIndex >= 0 }

// softField 返回模型里 SoftDeletes 字段的可写指针。
func (m *meta) softField(rv reflect.Value) *SoftDeletes {
	if m.SoftBaseIndex < 0 {
		return nil
	}
	sd, _ := rv.Field(m.SoftBaseIndex).Addr().Interface().(*SoftDeletes)
	return sd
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
