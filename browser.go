package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	cdpage "github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

type browserInput struct {
	Op    string `json:"op"`
	URL   string `json:"url"`
	Tab   int    `json:"tab"`
	Field string `json:"field"`
	Text  string `json:"text"`
}
type browserTab struct {
	ctx   context.Context
	close context.CancelFunc
}
type webDesk struct {
	sync.Mutex
	tabs []browserTab
	stop context.CancelFunc
	path string
}

var desk webDesk

func (d *webDesk) reset() {
	if d.stop != nil {
		d.stop()
	}
	d.stop = nil
	d.tabs = nil
}
func (d *webDesk) shutdown() { d.Lock(); defer d.Unlock(); d.reset() }
func webAddress(s string) bool {
	u, e := url.Parse(s)
	return e == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(s, "\\\r\n")
}
func (d *webDesk) openTab() error {
	var t browserTab
	if d.stop == nil {
		opts := []chromedp.ExecAllocatorOption{chromedp.NoFirstRun, chromedp.NoDefaultBrowserCheck, chromedp.Flag("disable-extensions", true), chromedp.Flag("disable-sync", true), chromedp.Flag("disable-background-networking", true)}
		if d.path != "" {
			opts = append(opts, chromedp.ExecPath(d.path))
		}
		if runtime.GOOS != "windows" {
			opts = append(opts, chromedp.Headless, chromedp.Flag("disable-gpu", true))
		}
		alloc, stop := chromedp.NewExecAllocator(context.Background(), opts...)
		t.ctx, t.close = chromedp.NewContext(alloc)
		d.stop = func() { t.close(); stop() }
	} else {
		if len(d.tabs) >= 10 {
			return errors.New("Открыто 10 вкладок. Заверши сеанс браузера.")
		}
		t.ctx, t.close = chromedp.NewContext(d.tabs[0].ctx)
	}
	timer := time.AfterFunc(22*time.Second, t.close)
	err := chromedp.Do(t.ctx)
	timer.Stop()
	if err != nil {
		t.close()
		if len(d.tabs) == 0 {
			d.reset()
		}
		return errors.New("Не удалось открыть отдельное окно. Проверь установку Chrome или Edge.")
	}
	d.tabs = append(d.tabs, t)
	return nil
}
func (d *webDesk) action(parent context.Context, in browserInput) (string, error) {
	d.Lock()
	defer d.Unlock()
	if parent.Err() != nil {
		return "", parent.Err()
	}
	if len(d.tabs) > 0 && d.tabs[0].ctx.Err() != nil {
		d.reset()
	}
	switch in.Op {
	case "end":
		d.reset()
		return "Отдельный браузер закрыт.", nil
	case "tabs":
		var items []string
		for i, t := range d.tabs {
			ctx, cancel := context.WithTimeout(t.ctx, 2*time.Second)
			title, err := chromedp.Run(ctx, chromedp.Title())
			cancel()
			if err == nil {
				items = append(items, fmt.Sprintf("%d — %s", i+1, title))
			}
		}
		if len(items) == 0 {
			return "Нет открытых вкладок.", nil
		}
		return strings.Join(items, "\n"), nil
	case "open":
		if !webAddress(in.URL) {
			return "", errors.New("Укажи http или https без данных входа.")
		}
		if err := d.openTab(); err != nil {
			return "", err
		}
		in.Tab = len(d.tabs)
	case "switch", "read", "fill", "click":
	default:
		return "", errors.New("Неизвестная операция браузера.")
	}
	if in.Tab < 1 || in.Tab > len(d.tabs) {
		return "", errors.New("Уточни номер вкладки через tabs.")
	}
	ctx, cancel := context.WithTimeout(d.tabs[in.Tab-1].ctx, 25*time.Second)
	defer cancel()
	stop := context.AfterFunc(parent, cancel)
	defer stop()
	if in.Op == "open" {
		if err := chromedp.Do(ctx, chromedp.Navigate(in.URL)); err != nil {
			return "", errors.New("Не удалось загрузить страницу.")
		}
	}
	if in.Op == "switch" || in.Op == "open" {
		err := chromedp.Do(ctx, chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
			_, e := cdp.Call(ctx, t, cdpage.BringToFront, cdp.Empty{})
			return e
		}))
		if err != nil {
			return "", errors.New("Вкладка недоступна.")
		}
	}
	location, err := chromedp.Run(ctx, chromedp.Location())
	if err != nil || !webAddress(location) {
		return "", errors.New("Страница недоступна.")
	}
	if in.Op == "fill" || in.Op == "click" {
		if in.URL != location || in.Field == "" {
			return "", errors.New("Укажи текущий URL из read и точное название элемента.")
		}
	}
	payload, _ := json.Marshal(in)
	const evaluate = `(q=>{
 const visible=e=>e.getClientRects().length&&getComputedStyle(e).visibility!=='hidden'&&!e.disabled;
 const label=e=>(e.getAttribute('aria-label')||e.labels?.[0]?.innerText||e.placeholder||e.innerText||e.name||e.title||'').trim().slice(0,160);
 const fields=[...document.querySelectorAll('textarea,input')].filter(e=>visible(e)&&!e.readOnly&&['text','email','search','tel','url','textarea'].includes(e.type)&&!/password|one-time|cc-|парол|секрет|код подтверждения/i.test([e.autocomplete,e.name,e.id,label(e)].join(' ')));
 const buttons=[...document.querySelectorAll('button,a[href],[role="button"]')].filter(e=>visible(e)&&(!e.href||/^https?:/.test(e.href)));
 if(q.op==='fill'||q.op==='click'){
  if(location.href!==q.url)return 'Отмена. Страница изменилась.';
  const matches=(q.op==='fill'?fields:buttons).filter(e=>label(e)===q.field);
  if(matches.length!==1)return 'Нет единственного совпадения. Прочитай страницу ещё раз.';
  const e=matches[0];
  if(q.op==='click'){e.click();return 'Нажатие передано. Проверь результат через read.'}
  e.focus();
  const proto=e.tagName==='TEXTAREA'?HTMLTextAreaElement.prototype:HTMLInputElement.prototype;
  Object.getOwnPropertyDescriptor(proto,'value').set.call(e,q.text);
  e.dispatchEvent(new Event('input',{bubbles:true}));e.dispatchEvent(new Event('change',{bubbles:true}));
  return 'Поле заполнено без отправки формы.';
 }
 return JSON.stringify({url:location.href,title:document.title,fields:fields.map(label).filter(Boolean).slice(0,40),buttons:buttons.map(label).filter(Boolean).slice(0,60),text:document.body?.innerText.slice(0,12000)});
})(`
	text, err := chromedp.Run(ctx, chromedp.Evaluate[string](evaluate+string(payload)+")"))
	if err != nil {
		return "", errors.New("Вкладка изменилась или закрыта. Проверь результат перед повтором.")
	}
	return fmt.Sprintf("Вкладка %d\n%s", in.Tab, text), nil
}
func browserAPI(w http.ResponseWriter, r *http.Request) {
	var in browserInput
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in) != nil {
		http.Error(w, "Некорректный запрос.", 400)
		return
	}
	text, err := desk.action(r.Context(), in)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	jsonOut(w, map[string]string{"text": text})
}
