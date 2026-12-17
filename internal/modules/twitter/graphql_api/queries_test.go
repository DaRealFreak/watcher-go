package graphql_api

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// capturedTweetResultURL is the URL of a request the web client sent in a (logged out) browser in 2026-12.
// The query isn't used by the module, but it shares its provided variables with the timeline queries.
const capturedTweetResultURL = "https://api.x.com/graphql/6BnhmFnjXTM08b6pw6a3Hg/TweetResultByRestId" +
	"?variables=%7B%22restId%22%3A%222130037478379663637%22%2C%22withFocalTweet%22%3Atrue" +
	"%2C%22__relay_internal__pv__xclientsfeaturesappviewerisloggedinrelayprovider%22%3Afalse" +
	"%2C%22__relay_internal__pv__replydownvoteenabledrelayprovider%22%3Afalse" +
	"%2C%22__relay_internal__pv__xclientsfeaturestweetcomponentspostctapostctafetchenabledrelayprovider%22%3Atrue" +
	"%2C%22__relay_internal__pv__xclientsfeaturestweetcomponentsgrokanalyzepostrelayprovider%22%3Atrue" +
	"%2C%22__relay_internal__pv__xclientsfeaturestranslationgroktranslatedpostenabledrelayprovider%22%3Atrue" +
	"%2C%22__relay_internal__pv__xclientsfeaturestranslationnoteautotranslationenabledrelayprovider%22%3Atrue" +
	"%2C%22__relay_internal__pv__brandpartnerlabelenabledrelayprovider%22%3Afalse" +
	"%2C%22__relay_internal__pv__xclientsfeaturestweetcomponentsmediavideochaptersfetchenabledrelayprovider%22%3Afalse" +
	"%2C%22__relay_internal__pv__composerv2enabledrelayprovider%22%3Afalse" +
	"%2C%22__relay_internal__pv__xclientsfeaturestweetliveeventpostcontextliveeventpostcontextenabledrelayprovider" +
	"%22%3Atrue" +
	"%2C%22__relay_internal__pv__xclientsfeaturestweetsportspostcontextenabledrelayprovider%22%3Atrue%7D"

// The API accepts every order and encoding of the variables, but requests which differ from the ones of the
// web client stand out. The order of the variables, the names and values of the provided variables and the
// encoding of the URL have to stay identical to the request of the browser.
func TestGraphQLQueryURLMatchesWebClient(t *testing.T) {
	queryVariables := variables{
		{"restId", "2130037478379663637"},
		{"withFocalTweet", true},
	}

	for _, providedVariable := range timelineProvidedVariables(false) {
		// the two provided variables the timeline queries have in addition to the tweet query
		if providedVariable.Name == pvSupplementaryFrame || providedVariable.Name == pvUserBioAutoTranslation {
			continue
		}

		queryVariables = append(queryVariables, providedVariable)
	}

	requestURL, err := graphQLQuery{ID: "6BnhmFnjXTM08b6pw6a3Hg", Name: "TweetResultByRestId"}.url(queryVariables)

	assert.NoError(t, err)
	assert.Equal(t, capturedTweetResultURL, requestURL)
}

// The web client sets the variables with URLSearchParams, which encodes differently than url.QueryEscape
// ("~" gets escaped, "*" doesn't) and doesn't escape HTML characters in the JSON like json.Marshal does.
func TestGraphQLQueryURLEncodesLikeURLSearchParams(t *testing.T) {
	requestURL, err := graphQLQuery{ID: "id", Name: "Name"}.url(variables{
		{"rawQuery", "(from:nasa) until:2026-12-18 filter:links"},
		{"cursor", nil},
		{"special", "a~b*c<d>&e"},
	})

	assert.NoError(t, err)
	assert.Equal(t,
		"https://api.x.com/graphql/id/Name?variables="+
			"%7B%22rawQuery%22%3A%22%28from%3Anasa%29+until%3A2026-12-18+filter%3Alinks%22"+
			"%2C%22cursor%22%3Anull"+
			"%2C%22special%22%3A%22a%7Eb*c%3Cd%3E%26e%22%7D",
		requestURL,
	)
}
