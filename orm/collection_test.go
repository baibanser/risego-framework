package orm_test

import (
	"testing"

	"github.com/baibanser/risego-framework/orm"
)

type collItem struct {
	ID     int64
	Name   string
	Status string
	Score  int
}

func sampleCollection() orm.Collection[collItem] {
	return orm.NewCollection([]*collItem{
		{ID: 1, Name: "alice", Status: "active", Score: 10},
		{ID: 2, Name: "bob", Status: "active", Score: 20},
		{ID: 3, Name: "carol", Status: "disabled", Score: 5},
		{ID: 4, Name: "dave", Status: "active", Score: 15},
	})
}

func TestCollectionBasics(t *testing.T) {
	c := sampleCollection()

	if c.Len() != 4 {
		t.Fatalf("Len 错误: %d", c.Len())
	}
	if c.IsEmpty() {
		t.Fatal("非空集合不应 IsEmpty")
	}
	if c.First().Name != "alice" {
		t.Fatalf("First 错误: %v", c.First())
	}
	if c.Last().Name != "dave" {
		t.Fatalf("Last 错误: %v", c.Last())
	}

	// 空集合
	var empty orm.Collection[collItem]
	if !empty.IsEmpty() || empty.First() != nil || empty.Last() != nil {
		t.Fatal("空集合行为不符")
	}
}

func TestCollectionFilterReject(t *testing.T) {
	c := sampleCollection()

	active := c.Filter(func(i *collItem) bool { return i.Status == "active" })
	if active.Len() != 3 {
		t.Fatalf("Filter 结果错误: %d", active.Len())
	}

	disabled := c.Reject(func(i *collItem) bool { return i.Status == "active" })
	if disabled.Len() != 1 || disabled.First().Name != "carol" {
		t.Fatalf("Reject 结果错误: %v", disabled)
	}

	// 原集合不受影响（Filter 返回新集合）
	if c.Len() != 4 {
		t.Fatalf("Filter 不应修改原集合: %d", c.Len())
	}
}

func TestCollectionPluckAndSum(t *testing.T) {
	c := sampleCollection()

	names := orm.Pluck(c, func(i *collItem) string { return i.Name })
	if len(names) != 4 || names[0] != "alice" || names[3] != "dave" {
		t.Fatalf("Pluck 错误: %v", names)
	}

	total := orm.Sum(c, func(i *collItem) int { return i.Score })
	if total != 50 {
		t.Fatalf("Sum 期望 50，实际 %d", total)
	}

	// 浮点求和
	avg := orm.Sum(c, func(i *collItem) float64 { return float64(i.Score) / 2 })
	if avg != 25 {
		t.Fatalf("浮点 Sum 错误: %v", avg)
	}
}

func TestCollectionPluckMap(t *testing.T) {
	c := sampleCollection()
	byID := orm.PluckMap(c,
		func(i *collItem) int64 { return i.ID },
		func(i *collItem) string { return i.Name },
	)
	if len(byID) != 4 || byID[2] != "bob" {
		t.Fatalf("PluckMap 错误: %v", byID)
	}
}

func TestCollectionGroupBy(t *testing.T) {
	c := sampleCollection()
	groups := orm.GroupBy(c, func(i *collItem) string { return i.Status })

	if len(groups) != 2 {
		t.Fatalf("分组数错误: %d", len(groups))
	}
	if groups["active"].Len() != 3 {
		t.Fatalf("active 组数量错误: %d", groups["active"].Len())
	}
	if groups["disabled"].Len() != 1 {
		t.Fatalf("disabled 组数量错误: %d", groups["disabled"].Len())
	}
}

func TestCollectionSortAndChunk(t *testing.T) {
	c := sampleCollection()

	// 按分数升序
	c.Sort(func(a, b *collItem) bool { return a.Score < b.Score })
	if c[0].Name != "carol" || c[3].Name != "bob" {
		t.Fatalf("Sort 错误: %v", orm.Pluck(c, func(i *collItem) string { return i.Name }))
	}

	// 分块
	chunks := c.Chunk(3)
	if len(chunks) != 2 || chunks[0].Len() != 3 || chunks[1].Len() != 1 {
		t.Fatalf("Chunk 错误: %d 块", len(chunks))
	}

	// size<=0 时不应 panic 或死循环
	if len(c.Chunk(0)) != 4 {
		t.Fatal("Chunk(0) 应退化为每块 1 个")
	}
}

func TestCollectionEach(t *testing.T) {
	c := sampleCollection()

	var visited []string
	c.Each(func(i int, item *collItem) bool {
		visited = append(visited, item.Name)
		return true // 继续
	})
	if len(visited) != 4 {
		t.Fatalf("Each 遍历数量错误: %d", len(visited))
	}

	// 提前终止：返回 false
	visited = nil
	c.Each(func(i int, item *collItem) bool {
		visited = append(visited, item.Name)
		return i < 1 // 第 2 个之后停止
	})
	if len(visited) != 2 {
		t.Fatalf("Each 提前终止失效: %d", len(visited))
	}
}

// Map 在 Go 里不能是方法（不支持泛型方法），用包级函数。
func TestCollectionMap(t *testing.T) {
	c := sampleCollection()
	names := orm.Map(c, func(i *collItem) string { return i.Name })
	if len(names) != 4 || names[1] != "bob" {
		t.Fatalf("Map 错误: %v", names)
	}

	// 转成另一种类型
	ids := orm.Map(c, func(i *collItem) int64 { return i.ID * 10 })
	if ids[0] != 10 || ids[3] != 40 {
		t.Fatalf("Map 类型转换错误: %v", ids)
	}
}
