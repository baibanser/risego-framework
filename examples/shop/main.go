// 示例商店：演示事务扣库存、关联预载、分页、会话鉴权。
//
//	cd examples/shop && go run .        # http://127.0.0.1:8000
//	go run . route:list                 # 看有哪些路由
//
// 后台：/admin/login，账号 admin / admin123。
// 需要本地 PostgreSQL，连接信息在 config/database.yaml。
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	rise "github.com/baibanser/risego-framework"
	"github.com/baibanser/risego-framework/console"
	"github.com/baibanser/risego-framework/exception"

	// Trace 面板能力：app.trace=true 且 debug 时 Boot 自动挂载。
	_ "github.com/baibanser/risego-framework/trace"

	"github.com/baibanser/risego-framework/examples/shop/route"
)

func main() {
	app := rise.New()
	if err := app.Boot(rise.WithBasePath(".")); err != nil {
		log.Fatal(err)
	}
	defer app.Close()

	app.SetErrorRenderer(&exception.Renderer{Debug: app.IsDebug()})

	if err := ensureSchema(app); err != nil {
		log.Fatalf("初始化数据库失败: %v\n请检查 config/database.yaml 或环境变量", err)
	}

	route.Register(app)

	// 带参数走命令行（内置 list / route:list），不带参数起服务
	k := console.New(app)
	if len(os.Args) > 1 {
		os.Exit(k.Run(os.Args[1:]))
	}

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

// schema 是示例用的建表语句。真实项目请用 goose / atlas 管理迁移。
const schema = `
CREATE TABLE IF NOT EXISTS product (
    id         BIGSERIAL PRIMARY KEY,
    name       TEXT NOT NULL,
    price      NUMERIC(10,2) NOT NULL,
    stock      INT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS shop_order (
    id         BIGSERIAL PRIMARY KEY,
    user_id    BIGINT NOT NULL,
    total      NUMERIC(10,2) NOT NULL DEFAULT 0,
    status     INT NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS order_item (
    id         BIGSERIAL PRIMARY KEY,
    order_id   BIGINT NOT NULL REFERENCES shop_order(id) ON DELETE CASCADE,
    product_id BIGINT NOT NULL REFERENCES product(id),
    title      TEXT NOT NULL,
    price      NUMERIC(10,2) NOT NULL,
    qty        INT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_order_item_order ON order_item (order_id);

CREATE TABLE IF NOT EXISTS admin_user (
    id       BIGSERIAL PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    password TEXT NOT NULL,
    name     TEXT NOT NULL
);
`

var seedProducts = []struct {
	name  string
	price float64
	stock int
}{
	{"机械键盘", 399.00, 12},
	{"人体工学椅", 1299.00, 3},
	{"显示器支架", 239.00, 0},
}

func ensureSchema(app *rise.App) error {
	conn, err := app.DB()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if _, err := conn.Exec(ctx, schema); err != nil {
		return fmt.Errorf("建表失败: %w", err)
	}

	var n int64
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM product").Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}

	for _, p := range seedProducts {
		if _, err := conn.Exec(ctx,
			`INSERT INTO product (name, price, stock) VALUES ($1, $2, $3)`,
			p.name, p.price, p.stock,
		); err != nil {
			return err
		}
	}

	if _, err := conn.Exec(ctx,
		`INSERT INTO admin_user (username, password, name) VALUES ($1, $2, $3)
		 ON CONFLICT (username) DO NOTHING`,
		"admin", "admin123", "管理员",
	); err != nil {
		return err
	}

	log.Printf("已灌入 %d 件商品与 1 个后台账号", len(seedProducts))
	return nil
}
