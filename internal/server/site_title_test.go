package server

import (
	"strings"
	"testing"
)

func TestReplaceTitleHeaderBrand(t *testing.T) {
	index := `<html><head><title>LiteProbe 探针</title></head><body><h1 id="title"><a href="/" class="logo"><svg></svg><span>LiteProbe 探针</span></a></h1></body></html>`
	got := replaceTitle(index, "LiteProbe")
	if strings.Contains(got, "探针") {
		t.Fatalf("default title still in page: %s", got)
	}
	if !strings.Contains(got, "<title>LiteProbe</title>") || !strings.Contains(got, "<span>LiteProbe</span>") {
		t.Fatalf("custom title not injected: %s", got)
	}

	node := `<html><head><title>节点详情</title></head><body><h1><a href="/" class="logo"><svg></svg><span id="site">LiteProbe</span></a></h1></body></html>`
	got = replaceTitle(node, "My <Probe>")
	if !strings.Contains(got, "<title>节点详情</title>") {
		t.Fatalf("node page title overwritten: %s", got)
	}
	if !strings.Contains(got, `<span id="site">My &lt;Probe&gt;</span>`) {
		t.Fatalf("node page brand not injected/escaped: %s", got)
	}
}
