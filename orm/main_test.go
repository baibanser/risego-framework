package orm_test

import (
	"os"
	"testing"

	"github.com/baibanser/risego-framework/internal/testdb"
)

// 用独立的库，避免与示例项目或其他包的测试共用表导致建/删互相干扰。
func TestMain(m *testing.M) {
	testdb.UseDatabase("risego_test_orm")
	os.Exit(m.Run())
}
