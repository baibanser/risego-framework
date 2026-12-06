// Package testdb 为集成测试提供真实 PostgreSQL 连接。
//
// 连接参数来自环境变量，默认值对应本地开发环境（root/root@127.0.0.1:5432）。
// 连不上时调用方应 t.Skip，保证在没有数据库的 CI 上也能跑单元测试。
package testdb

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	pgxlib "github.com/jackc/pgx/v5"

	"github.com/baibanser/risego-framework/db"
	"github.com/baibanser/risego-framework/db/pgx"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func host() string { return env("RISEGO_PG_HOST", "127.0.0.1") }
func port() int {
	var p int
	_, _ = fmt.Sscanf(env("RISEGO_PG_PORT", "5432"), "%d", &p)
	if p == 0 {
		p = 5432
	}
	return p
}
func user() string     { return env("RISEGO_PG_USER", "root") }
func password() string { return env("RISEGO_PG_PASSWORD", "root") }

// override 由 UseDatabase 设置，优先于环境变量。
var override string

func dbname() string {
	if override != "" {
		return override
	}
	return env("RISEGO_PG_DATABASE", "risego_test")
}

// UseDatabase 让当前包的测试使用独立库。
//
// 同一个测试库被多个包的测试共用时，表的建/删会互相干扰：
// 比如示例项目建了 order_item 并外键引用 product，
// ORM 测试再 DROP TABLE product 就会失败（有依赖对象）。
// 在 TestMain 里调一次即可：
//
//	func TestMain(m *testing.M) {
//		testdb.UseDatabase("risego_test_orm")
//		os.Exit(m.Run())
//	}
func UseDatabase(name string) { override = name }

// DSNFor 返回指向指定数据库的连接串。
func DSNFor(db string) string {
	return pgx.DSN(host(), port(), db, user(), password())
}

// DSN 返回测试库的连接串。
func DSN() string { return DSNFor(dbname()) }

// Open 返回测试库连接；数据库不存在时自动创建，连不上则跳过测试。
func Open(t *testing.T) *pgx.Conn {
	t.Helper()

	if err := ensureDatabase(t); err != nil {
		t.Skipf("跳过集成测试：%v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, err := pgx.Open(ctx, DSN())
	if err != nil {
		t.Skipf("跳过集成测试：%v", err)
	}
	t.Cleanup(conn.Close)
	return conn
}

// ensureDatabase 连接 postgres 库并确保测试库存在。
//
// 结果按库名缓存：每次 Open 都去连一次管理库是浪费，而且 CI 上
// 「多个包的测试并行跑」时并发 CREATE DATABASE 容易互相干扰
// （其中一个会拿到 42P04 或 55006 之类的错误）。
// 缓存后同一个包里只有第一次真正去建库。
var (
	ensuredMu sync.Mutex
	ensured   = map[string]error{}
)

func ensureDatabase(t *testing.T) error {
	t.Helper()

	name := dbname()

	ensuredMu.Lock()
	if err, ok := ensured[name]; ok {
		ensuredMu.Unlock()
		return err
	}
	ensuredMu.Unlock()

	err := createDatabaseIfMissing(name)

	ensuredMu.Lock()
	// 只缓存成功结果：失败可能是暂时的（PG 还没 ready），
	// 缓存失败会让后续所有测试都跳过。
	if err == nil {
		ensured[name] = nil
	}
	ensuredMu.Unlock()

	return err
}

// createDatabaseIfMissing 真正去建库。
func createDatabaseIfMissing(name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	admin, err := pgxlib.Connect(ctx, DSNFor("postgres"))
	if err != nil {
		return fmt.Errorf("连接 postgres 失败: %w", err)
	}
	defer func() { _ = admin.Close(context.Background()) }()

	var exists bool
	err = admin.QueryRow(ctx,
		"SELECT EXISTS(SELECT 1 FROM pg_database WHERE datname = $1)", name).Scan(&exists)
	if err != nil {
		return fmt.Errorf("查询数据库是否存在失败: %w", err)
	}
	if exists {
		return nil
	}

	if _, err := admin.Exec(ctx, `CREATE DATABASE "`+name+`"`); err != nil {
		var pgErr interface{ SQLState() string }
		if errors.As(err, &pgErr) {
			// 42P04 已存在；55006 有人正在建（并发 CREATE DATABASE）
			switch pgErr.SQLState() {
			case "42P04", "55006":
				return nil
			}
		}
		return fmt.Errorf("创建数据库失败: %w", err)
	}
	return nil
}

// OpenConn 返回 db.Conn（部分测试直接操查询构造器，不需要 *pgx.Conn 的具体类型）。
func OpenConn(t *testing.T) db.Conn {
	t.Helper()
	return Open(t)
}
