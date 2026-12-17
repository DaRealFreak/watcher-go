package graphql_api

import (
	"fmt"
	"strings"
)

// TwitterError is the struct of the error API responses
type TwitterError struct {
	Errors []struct {
		Message string `json:"message"`
		Code    string `json:"code"`
		Details string `json:"details"`
	} `json:"errors"`
}

// Error returns the occurred API error message
func (e TwitterError) Error() string {
	errorMessage := ""

	for _, singleError := range e.Errors {
		errorMessage += fmt.Sprintf("%s (%s)", singleError.Details, singleError.Message)
	}

	return errorMessage
}

// GraphQLError is an error of the graphQL API. These get returned with a 200 status code
// next to the data of the response, which is missing the part the error occurred in
type GraphQLError struct {
	Message string `json:"message"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
}

// responseErrors is the error part of the graphQL API responses
type responseErrors struct {
	Errors []GraphQLError `json:"errors"`
}

// GraphQLErrors are the errors of a graphQL API response, which is missing the requested data
type GraphQLErrors []GraphQLError

// Error returns the messages of the occurred API errors
func (e GraphQLErrors) Error() string {
	messages := make([]string, 0, len(e))
	for _, singleError := range e {
		messages = append(messages, singleError.Message)
	}

	return "graphQL API error: " + strings.Join(messages, ", ")
}

// AccountSuspendedError is returned if the API denies a request, because the account of the session got suspended.
// Suspended accounts can still read profiles, timelines and tweets, but they can't use the search anymore
type AccountSuspendedError struct {
	Message string
}

func (e AccountSuspendedError) Error() string {
	return "the request got denied, because the twitter account of the session is suspended: " + e.Message
}

// requestError returns the error for a response, which is missing the requested data.
// Responses containing the data are fine, even if errors occurred in other parts of them
func (e responseErrors) requestError() error {
	if len(e.Errors) == 0 {
		return nil
	}

	for _, singleError := range e.Errors {
		// f.e. "ProductDisabled: Closed gate stopped execution of the pipeline (MediaTabSrpDenySuspendedUsers)"
		if strings.Contains(singleError.Message, "DenySuspendedUsers") {
			return AccountSuspendedError{Message: singleError.Message}
		}
	}

	return GraphQLErrors(e.Errors)
}
