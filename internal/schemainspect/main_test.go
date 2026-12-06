package schemainspect_test

import (
	"os"
	"testing"

	"github.com/baibanser/risego-framework/internal/testdb"
)

func TestMain(m *testing.M) {
	testdb.UseDatabase("risego_test_inspect")
	os.Exit(m.Run())
}
