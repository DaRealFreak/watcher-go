package graphql_api

import (
	"bytes"
	"encoding/json"
	"strings"
)

const (
	// apiBaseURL is the host the web client (x-web) sends its API requests to
	apiBaseURL = "https://api.x.com"
	// graphQLBaseURL is the endpoint of the persisted queries, followed by /{query ID}/{query name}
	graphQLBaseURL = apiBaseURL + "/graphql"
)

// graphQLQuery is a persisted query of the web client, the API resolves it by its ID
type graphQLQuery struct {
	ID   string
	Name string
}

// persisted queries of the web client. X replaces the ID whenever it changes a query,
// requests with a removed ID get answered with a QueryNotFoundError.
// The current IDs are listed in the script chunks of https://x.com/ next to the query name
// (params:{id:`...`,metadata:{},name:`...`,operationKind:`query`}).
// nolint: gochecknoglobals
var (
	queryUserByScreenName  = graphQLQuery{ID: "zV0Dg3IJsSZwNMPbNX_EEw", Name: "UserByScreenName"}
	queryUserIDRedirect    = graphQLQuery{ID: "mZ3UuKyePiVbTYLMbssanA", Name: "userIdRedirectQuery"}
	queryUserPhotoTimeline = graphQLQuery{ID: "AJDwrsCtwlJeMiUmA8S9sw", Name: "UserPhotoTimeline"}
	queryUserVideoTimeline = graphQLQuery{ID: "s_tH64jsbW4n44rmptBZTQ", Name: "UserVideoTimeline"}
	querySearchByRawQuery  = graphQLQuery{ID: "4wKDHuoq6WAjrJg21z5VAg", Name: "SearchByRawQuery"}
	queryTweetDetail       = graphQLQuery{ID: "qx-zOZjx07o3yoUc4X90tQ", Name: "TweetDetail"}
)

// variable is a single variable of a persisted query
type variable struct {
	Name  string
	Value interface{}
}

// variables are the variables of a persisted query. The web client sends them in the order of the
// query definition (including the unset ones as null), so the order is kept instead of using a map
type variables []variable

// MarshalJSON encodes the variables as JSON object in their defined order
func (v variables) MarshalJSON() ([]byte, error) {
	buf := &bytes.Buffer{}
	encoder := json.NewEncoder(buf)
	// the web client uses JSON.stringify, which doesn't escape HTML characters
	encoder.SetEscapeHTML(false)

	buf.WriteByte('{')

	for i, single := range v {
		if i > 0 {
			buf.WriteByte(',')
		}

		if err := encoder.Encode(single.Name); err != nil {
			return nil, err
		}

		// the encoder terminates every value with a newline
		buf.Truncate(buf.Len() - 1)
		buf.WriteByte(':')

		if err := encoder.Encode(single.Value); err != nil {
			return nil, err
		}

		buf.Truncate(buf.Len() - 1)
	}

	buf.WriteByte('}')

	return buf.Bytes(), nil
}

// names of the provided variables: feature switches of the web client, which it sends as variables of the queries
const (
	providedVariablePrefix = "__relay_internal__pv__"

	pvViewerIsLoggedIn       = providedVariablePrefix + "xclientsfeaturesappviewerisloggedinrelayprovider"
	pvViewerCanSendMoney     = providedVariablePrefix + "xclientsfeaturesappviewercansendmoneyrelayprovider"
	pvSupplementaryFrame     = providedVariablePrefix + "xclientsfeaturestweetcomponentssupplementaryframeenabledrelayprovider"
	pvReplyDownvote          = providedVariablePrefix + "replydownvoteenabledrelayprovider"
	pvPostCtaFetch           = providedVariablePrefix + "xclientsfeaturestweetcomponentspostctapostctafetchenabledrelayprovider"
	pvGrokAnalyzePost        = providedVariablePrefix + "xclientsfeaturestweetcomponentsgrokanalyzepostrelayprovider"
	pvGrokTranslatedPost     = providedVariablePrefix + "xclientsfeaturestranslationgroktranslatedpostenabledrelayprovider"
	pvNoteAutoTranslation    = providedVariablePrefix + "xclientsfeaturestranslationnoteautotranslationenabledrelayprovider"
	pvBrandPartnerLabel      = providedVariablePrefix + "brandpartnerlabelenabledrelayprovider"
	pvVideoChaptersFetch     = providedVariablePrefix + "xclientsfeaturestweetcomponentsmediavideochaptersfetchenabledrelayprovider"
	pvComposerV2             = providedVariablePrefix + "composerv2enabledrelayprovider"
	pvLiveEventPostContext   = providedVariablePrefix + "xclientsfeaturestweetliveeventpostcontextliveeventpostcontextenabledrelayprovider"
	pvSportsPostContext      = providedVariablePrefix + "xclientsfeaturestweetsportspostcontextenabledrelayprovider"
	pvUserBioAutoTranslation = providedVariablePrefix + "timelineuserbioautotranslationrelayprovider"
)

// timelineProvidedVariables returns the provided variables of the queries returning tweet timelines
// in the order and with the values the web client sends them
func timelineProvidedVariables(loggedIn bool) variables {
	return variables{
		{pvViewerIsLoggedIn, loggedIn},
		{pvSupplementaryFrame, false},
		{pvReplyDownvote, false},
		{pvPostCtaFetch, true},
		{pvGrokAnalyzePost, true},
		{pvGrokTranslatedPost, true},
		{pvNoteAutoTranslation, true},
		{pvBrandPartnerLabel, false},
		{pvVideoChaptersFetch, false},
		{pvComposerV2, false},
		{pvLiveEventPostContext, true},
		{pvSportsPostContext, true},
		{pvUserBioAutoTranslation, true},
	}
}

// userProvidedVariables returns the provided variables of the UserByScreenName query
func userProvidedVariables(loggedIn bool) variables {
	return variables{
		{pvViewerCanSendMoney, false},
		{pvViewerIsLoggedIn, loggedIn},
	}
}

// formURLEncode encodes the value like the URLSearchParams of the browsers do
// (application/x-www-form-urlencoded), which the web client uses to append the variables to the URL
func formURLEncode(value string) string {
	const upperHex = "0123456789ABCDEF"

	var sb strings.Builder

	for i := 0; i < len(value); i++ {
		c := value[i]

		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			c == '*', c == '-', c == '.', c == '_':
			sb.WriteByte(c)
		case c == ' ':
			sb.WriteByte('+')
		default:
			sb.WriteByte('%')
			sb.WriteByte(upperHex[c>>4])
			sb.WriteByte(upperHex[c&15])
		}
	}

	return sb.String()
}

// url returns the request URL of the query with the passed variables
func (q graphQLQuery) url(queryVariables variables) (string, error) {
	encoded, err := queryVariables.MarshalJSON()
	if err != nil {
		return "", err
	}

	return graphQLBaseURL + "/" + q.ID + "/" + q.Name + "?variables=" + formURLEncode(string(encoded)), nil
}
