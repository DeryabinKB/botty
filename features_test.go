package main

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestBingParse(t *testing.T) {
	target := "https://www.dns-shop.ru/catalog/rtx-5070/"
	wrapped := "https://www.bing.com/ck/a?!&amp;&amp;p=abc&amp;u=a1" + base64.RawURLEncoding.EncodeToString([]byte(target)) + "&amp;ntb=1"
	page := `<ol id="b_results"><li class="b_algo" data-id><div class="b_tpcn">x</div><h2 class=""><a target="_blank" href="` + wrapped + `" h="ID=SERP">Видеокарты <strong>RTX 5070</strong> — DNS</a></h2><div class="b_caption"><p class="b_lineclamp2">Цены от 59&nbsp;999 ₽</p></div></li>` +
		`<li class="b_algo"><h2><a href="https://market.yandex.ru/x">Маркет</a></h2><p>Сниппет 2</p></li></ol>`
	parts := strings.Split(page, `<li class="b_algo"`)
	got := []webResult{}
	for _, part := range parts[1:] {
		m := reBingItem.FindStringSubmatch(part)
		link := bingTarget(strings.ReplaceAll(m[1], "&amp;", "&"))
		sn := reBingSnip.FindStringSubmatch(part)
		got = append(got, webResult{Title: cleanHTML(m[2]), URL: link, Snippet: cleanHTML(sn[1])})
	}
	if got[0].URL != target || got[0].Title != "Видеокарты RTX 5070 — DNS" || got[0].Snippet != "Цены от 59 999 ₽" || got[1].URL != "https://market.yandex.ru/x" {
		t.Fatalf("%+v", got)
	}
	if usable("https://www.bing.com/x") || usable("javascript:alert(1)") || !usable(target) {
		t.Fatal("usable")
	}
}

func TestDDGParse(t *testing.T) {
	page := `<a rel="nofollow" class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.com%2Fa&amp;rut=1">Заголовок</a> ... <a class="result__snippet" href="x">Текст <b>сниппета</b></a>`
	m := reResult.FindAllStringSubmatch(page, 8)
	if len(m) != 1 || cleanHTML(m[0][3]) != "Текст сниппета" {
		t.Fatalf("%q", m)
	}
}
