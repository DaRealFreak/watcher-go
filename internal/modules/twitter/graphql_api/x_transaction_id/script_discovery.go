package x_transaction_id

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const transactionHeaderName = "x-client-transaction-id"

var (
	// legacy web app (responsive-web): the webpack chunk map holds key:"ondemand.s" and later key:"<hash>"
	legacyOndemandKeyRe = regexp.MustCompile(`,([^,:]+):"ondemand\.s"`)
	// x-web app (2026-12 onwards): entry script of the client bundle, referenced by the homepage
	xWebEntryRe = regexp.MustCompile(`https://abs\.twimg\.com/x-web/[\w./-]*entry-client[\w.-]*\.js`)
	// static ES module imports: import{a as b}from"./assets/X.js" / import"./assets/X.js"
	staticImportRe = regexp.MustCompile(`(?:\bfrom|\bimport)\s*["'](\./[\w./-]+\.js)["']`)
	// the chunk applying the header to requests: headers.set(`x-client-transaction-id`,id)
	transactionHeaderSetRe = regexp.MustCompile("\\.set\\([\"'`]" + regexp.QuoteMeta(transactionHeaderName) + "[\"'`]")
	// lazily loaded module whose default export is used: import(`./X.js`).then(e=>e.default())
	lazyDefaultImportRe = regexp.MustCompile("import\\([\"'`](\\./[\\w./-]+\\.js)[\"'`]\\)\\.then\\(\\(?\\w+\\)?=>\\w+\\.default\\(\\)\\)")
)

// legacyOndemandURL returns the URL of the ondemand.s chunk of the legacy web app, if the homepage references it.
func legacyOndemandURL(homeHTML string) (string, bool) {
	keyMatch := legacyOndemandKeyRe.FindStringSubmatch(homeHTML)
	if keyMatch == nil {
		return "", false
	}

	ondemandPos := strings.Index(homeHTML, `"ondemand.s"`)
	valueRe := regexp.MustCompile(regexp.QuoteMeta(keyMatch[1]) + `:"(\w+)"`)
	valueMatch := valueRe.FindStringSubmatch(homeHTML[ondemandPos:])
	if valueMatch == nil {
		return "", false
	}

	return fmt.Sprintf("https://abs.twimg.com/responsive-web/client-web/ondemand.s.%sa.js", valueMatch[1]), true
}

// resolvedMatches resolves the first capture group of every match against the URL of the script it was found in.
func resolvedMatches(re *regexp.Regexp, baseURL string, js string) []string {
	base, err := url.Parse(baseURL)
	if err != nil {
		return nil
	}

	var urls []string
	seen := map[string]bool{}
	for _, match := range re.FindAllStringSubmatch(js, -1) {
		ref, refErr := url.Parse(match[1])
		if refErr != nil {
			continue
		}
		resolved := base.ResolveReference(ref).String()
		if !seen[resolved] {
			seen[resolved] = true
			urls = append(urls, resolved)
		}
	}

	return urls
}

// findTransactionScriptURLs returns the candidate URLs of the script containing the x-client-transaction-id code.
// The legacy web app loaded it as the "ondemand.s" chunk. The x-web app loads it lazily from the chunk applying
// the x-client-transaction-id header, which is statically imported by its entry script.
func findTransactionScriptURLs(homeHTML string, fetch func(string) (string, error)) ([]string, error) {
	if ondemandURL, ok := legacyOndemandURL(homeHTML); ok {
		return []string{ondemandURL}, nil
	}

	entryURL := xWebEntryRe.FindString(homeHTML)
	if entryURL == "" {
		return nil, fmt.Errorf("couldn't find the ondemand.s chunk or the x-web entry script in the homepage")
	}

	entryJS, err := fetch(entryURL)
	if err != nil {
		return nil, fmt.Errorf("error fetching x-web entry script: %w", err)
	}

	for _, chunkURL := range resolvedMatches(staticImportRe, entryURL, entryJS) {
		chunkJS, fetchErr := fetch(chunkURL)
		if fetchErr != nil {
			return nil, fmt.Errorf("error fetching x-web chunk: %w", fetchErr)
		}

		if !transactionHeaderSetRe.MatchString(chunkJS) {
			continue
		}

		if candidates := resolvedMatches(lazyDefaultImportRe, chunkURL, chunkJS); len(candidates) > 0 {
			return candidates, nil
		}
	}

	return nil, fmt.Errorf("couldn't find the %s chunk in the x-web scripts", transactionHeaderName)
}

// parseIndices extracts the "(x[NN], 16)" indices from the transaction script:
// the first one is the row index, the rest are the key byte indices.
func (h *XTransactionIdHandler) parseIndices(jsText string) (int, []int, error) {
	matches := h.indicesRegex.FindAllStringSubmatch(jsText, -1)
	if len(matches) == 0 {
		return 0, nil, fmt.Errorf("couldn't get KEY_BYTE indices")
	}

	keyByteIndices := make([]int, len(matches))
	for i, sub := range matches {
		idx, convErr := strconv.Atoi(sub[1])
		if convErr != nil {
			return 0, nil, fmt.Errorf("invalid index %q: %w", sub[1], convErr)
		}
		keyByteIndices[i] = idx
	}

	if len(keyByteIndices) < 2 {
		return 0, nil, fmt.Errorf("not enough key byte indices")
	}

	return keyByteIndices[0], keyByteIndices[1:], nil
}
