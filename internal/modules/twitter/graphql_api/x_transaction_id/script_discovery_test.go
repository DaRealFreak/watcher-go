package x_transaction_id

import (
	"fmt"
	"strings"
	"testing"

	"github.com/DaRealFreak/watcher-go/internal/modules/twitter/twitter_settings"
	"github.com/PuerkitoBio/goquery"
	"github.com/stretchr/testify/assert"
)

// trimmed copies of the x-web (2026-12) homepage and client bundle
const (
	xWebEntryURL       = "https://abs.twimg.com/x-web/x-web/entry-client-logged-out-01phHsHU.js"
	xWebMainChunkURL   = "https://abs.twimg.com/x-web/x-web/assets/BJ_7h5OS.js"
	xWebHeaderChunkURL = "https://abs.twimg.com/x-web/x-web/assets/DsyaFf7r.js"
	xWebTxChunkURL     = "https://abs.twimg.com/x-web/x-web/assets/Ceni36O-.js"

	xWebHomepage = `<!DOCTYPE html><html><head>` +
		`<meta name="twitter-site-verification" content="VDCrieDNmSkzYQGoywRqxKKz++LXzPRmcGLBclTD6l3mY3qpl5laPaQs2y7uu6l3"/>` +
		`<script nonce="abc">!function(){var stylesheetHref="https://abs.twimg.com/x-web/x-web/assets/styles-DHIPqt6O.css",` +
		`entryHref="https://abs.twimg.com/x-web/x-web/entry-client-logged-out-01phHsHU.js";}();</script>` +
		`</head><body></body></html>`

	xWebEntry = `const __vite__mapDeps=(i,m=__vite__mapDeps,d=(m.f||(m.f=["assets/D6r_2mx3.js","assets/CXnIdeoh.js"])))=>i.map(i=>d[i]);` +
		`import{a as e}from"./assets/DsyaFf7r.js";import{Ar as t,Br as n}from"./assets/BJ_7h5OS.js";` +
		`e(` + "`engagement-intercept-provider`" + `,()=>import("./assets/D6r_2mx3.js"));`

	// lists the header name but does not load the transaction code
	xWebHeaderChunk = `Hi=new Set([` + "`cookie`,`x-client-transaction-id`,`x-csrf-token`" + `]);` +
		`function a(){return import(` + "`./CXnIdeoh.js`" + `).then(e=>e.default())}`

	xWebMainChunk = `function Ys(){return ec??=F(()=>import(` + "`./Ceni36O-.js`" + `).then(e=>e.default()),__vite__mapDeps([0])),ec}` +
		`function Fve(e){return async function(t,n){let r=await Zs(t.url,t.method||` + "`GET`" + `,e);` +
		`if(r===void 0)return n(t);let i=new Headers(t.headers);return i.set(` + "`x-client-transaction-id`" + `,r),n({...t,headers:i})}}` +
		`function Other(){return import(` + "`./o3Zn6DiY.js`" + `)}`

	xWebTxChunk = `if(!Te){var[B,V]=[P[N(o.X,o.c,o.x,o.V,o.t)](e[20],16),P[R(o.K,o.B,o.A,o.s,o.Y)](` +
		`P[M(o.F,-o.r,-o.h,-o.v,-o.E)](P[N(o.Z,o.O,o.e,o.d,o.u)](e[5],16),P[N(o.W0,o.W1,o.W2,o.W3,o.W4)](e[5],16)),` +
		`P[N(o.W5,o.W6,o.W7,o.J,o.W8)](e[21],16))]}`
)

func fakeFetch(files map[string]string, fetched *[]string) func(string) (string, error) {
	return func(u string) (string, error) {
		*fetched = append(*fetched, u)
		content, ok := files[u]
		if !ok {
			return "", fmt.Errorf("unexpected fetch of %s", u)
		}
		return content, nil
	}
}

// Regression: the x-web homepage (2026-12) no longer references ondemand.s,
// which made session initialization fail with "couldn't find ondemand.s key".
func TestFindTransactionScriptURLsFollowsXWebBundle(t *testing.T) {
	var fetched []string
	urls, err := findTransactionScriptURLs(xWebHomepage, fakeFetch(map[string]string{
		xWebEntryURL:       xWebEntry,
		xWebHeaderChunkURL: xWebHeaderChunk,
		xWebMainChunkURL:   xWebMainChunk,
	}, &fetched))

	assert.NoError(t, err)
	assert.Equal(t, []string{xWebTxChunkURL}, urls)
	// lazily loaded chunks of the entry script are not fetched
	assert.NotContains(t, fetched, "https://abs.twimg.com/x-web/x-web/assets/D6r_2mx3.js")
}

func TestFindTransactionScriptURLsPrefersLegacyOndemandChunk(t *testing.T) {
	homepage := `<script>window.__SCRIPTS_LOADED__={};e.u=e=>e+"."+{cd34:"vendor",ab12:"ondemand.s"}[e]+"."+{cd34:"ffff",ab12:"1a2b3c4d"}[e]+"a.js"</script>`
	var fetched []string
	urls, err := findTransactionScriptURLs(homepage, fakeFetch(nil, &fetched))

	assert.NoError(t, err)
	assert.Equal(t, []string{"https://abs.twimg.com/responsive-web/client-web/ondemand.s.1a2b3c4da.js"}, urls)
	assert.Empty(t, fetched)
}

func TestFindTransactionScriptURLsFailsWithoutKnownBundle(t *testing.T) {
	var fetched []string
	_, err := findTransactionScriptURLs(`<html><body>maintenance</body></html>`, fakeFetch(nil, &fetched))
	assert.Error(t, err)

	_, err = findTransactionScriptURLs(xWebHomepage, fakeFetch(map[string]string{
		xWebEntryURL:       xWebEntry,
		xWebHeaderChunkURL: xWebHeaderChunk,
		xWebMainChunkURL:   `function Ys(){}`,
	}, &fetched))
	assert.ErrorContains(t, err, "x-client-transaction-id")
}

func TestParseIndicesOfXWebTransactionChunk(t *testing.T) {
	h := NewXTransactionIdHandler(nil, twitter_settings.TwitterSettings{})
	row, keyIndices, err := h.parseIndices(xWebTxChunk)

	assert.NoError(t, err)
	assert.Equal(t, 20, row)
	assert.Equal(t, []int{5, 5, 21}, keyIndices)

	_, _, err = h.parseIndices(`parseInt(t[1],16)`)
	assert.Error(t, err)
}

// Regression: x-web wraps the animation frames in <div id="loading-x-anim-svgs">
// next to a <style id="loading-x-anim-css">; both matched the frame selector and
// shifted the frame index.
func TestGet2DArrayOnlyUsesAnimationFrames(t *testing.T) {
	frame := func(i int) string {
		return fmt.Sprintf(`<svg viewBox="0 0 24 24" id="loading-x-anim-%d" aria-hidden="true"><g>`+
			`<path d="M18.244 2.25h3.308z"></path>`+
			`<path d="M 10,30 C %d,1 2,3 4,5 h 6 s 7,8 9 C 10,11 12,13 14,15"></path></g></svg>`, i, 100+i)
	}
	html := `<html><head><style id="loading-x-anim-css">.r-mz9i0{position:absolute}</style></head><body>` +
		`<div id="loading-x-anim-svgs">` + frame(0) + frame(1) + frame(2) + frame(3) + `</div></body></html>`
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	assert.NoError(t, err)

	// keyBytes[5] % 4 selects the frame
	h := &XTransactionIdHandler{keyBytes: []byte{0, 0, 0, 0, 0, 1}}
	arr, err := h.get2DArray(doc)

	assert.NoError(t, err)
	assert.Equal(t, [][]int{{101, 1, 2, 3, 4, 5, 6, 7, 8, 9}, {10, 11, 12, 13, 14, 15}}, arr)
}
