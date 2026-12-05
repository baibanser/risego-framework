// S4：验证「控制器返回什么，框架就输出什么」。
//
//	go run ./spikes/s4_response
package main

import (
	"fmt"

	rise "github.com/baibanser/risego-framework"
)

type User struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

func main() {
	cases := []struct {
		desc string
		in   any
	}{
		{"return nil", nil},
		{"return \"hello\"", "hello"},
		{"return []byte(\"raw\")", []byte("raw")},
		{"return map", map[string]any{"code": 0, "msg": "ok"}},
		{"return struct", User{ID: 1, Name: "张三"}},
		{"return []User", []User{{1, "张三"}, {2, "李四"}}},
		{"return rise.JSON(…, 201)", rise.JSON(map[string]any{"ok": true}, 201)},
		{"return rise.Redirect(…)", rise.Redirect("/login")},
	}

	fmt.Printf("%-30s %-6s %-32s %s\n", "控制器返回", "状态", "Content-Type", "Body")
	fmt.Println("────────────────────────────────────────────────────────────────────────────────")

	for _, c := range cases {
		resp, err := rise.Negotiate(c.in)
		if err != nil {
			panic(err)
		}
		body := string(resp.Body)
		if r := []rune(body); len(r) > 40 {
			body = string(r[:40]) + "…"
		}
		ct := resp.ContentType
		if ct == "" {
			ct = "(由 WriteTo 探测)"
		}
		fmt.Printf("%-30s %-6d %-32s %s\n", c.desc, resp.Status, ct, body)
	}
}
