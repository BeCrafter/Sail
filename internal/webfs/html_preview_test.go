package webfs

import (
	"bytes"
	"strings"
	"testing"
)

func TestHTMLDeclaresCharset(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want bool
	}{
		{"无声明", []byte("<html><head><title>中文</title></head></html>"), false},
		{"meta charset", []byte(`<meta charset="gbk">`), true},
		{"meta charset 大写", []byte(`<META CHARSET=UTF-8>`), true},
		{"http-equiv", []byte(`<meta http-equiv="Content-Type" content="text/html; charset=gb2312">`), true},
		{"xml encoding", []byte(`<?xml version="1.0" encoding="GBK"?><html></html>`), true},
		{"正文里的 encoding 不算", []byte(`<p>encoding=utf-8</p>`), false},
		{"utf-8 BOM", []byte{0xEF, 0xBB, 0xBF, '<', 'p', '>'}, true},
	}
	for _, c := range cases {
		if got := htmlDeclaresCharset(c.data); got != c.want {
			t.Errorf("%s: htmlDeclaresCharset = %v, 期望 %v", c.name, got, c.want)
		}
	}
}

func TestInjectHTMLPreviewCharset(t *testing.T) {
	body := injectHTMLPreviewCharset([]byte(`<!doctype html><html><head><title>中文</title></head><body>你好</body></html>`))
	if !bytes.Contains(body, []byte(htmlPreviewCharsetMeta)) {
		t.Fatalf("没有插入 UTF-8 声明: %s", body)
	}
	if i := bytes.Index(body, []byte("<head>")); i < 0 || bytes.Index(body, []byte(htmlPreviewCharsetMeta)) < i {
		t.Fatalf("声明应在 head 内: %s", body)
	}
	if bytes.Index(body, []byte(htmlPreviewCharsetMeta)) > 1024 {
		t.Fatalf("声明超出预扫描窗口: %s", body)
	}

	frag := injectHTMLPreviewCharset([]byte(`<p>你好</p>`))
	if !bytes.HasPrefix(frag, []byte(htmlPreviewCharsetMeta)) {
		t.Fatalf("无 head 时应插到文档开头: %s", frag)
	}

	// <header> 不能当成 <head>。
	header := injectHTMLPreviewCharset([]byte(`<header>你好</header>`))
	if !bytes.HasPrefix(header, []byte(htmlPreviewCharsetMeta)) {
		t.Fatalf("header 不应被当成 head: %s", header)
	}
}

func TestWithUTF8Charset(t *testing.T) {
	if got := withUTF8Charset("text/html"); !strings.Contains(strings.ToLower(got), "charset=utf-8") {
		t.Fatalf("应补上 utf-8,得到 %q", got)
	}
	if got := withUTF8Charset("text/html; charset=gbk"); got != "text/html; charset=gbk" {
		t.Fatalf("已有 charset 不应改写,得到 %q", got)
	}
	if contentTypeHasCharset("text/html") || !contentTypeHasCharset("text/html; charset=utf-8") {
		t.Fatal("charset 判断不对")
	}
}
