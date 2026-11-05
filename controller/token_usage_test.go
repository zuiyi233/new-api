package controller

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTokenUsageTestContext builds a gin context carrying the query string and,
// when userID is positive, the session user id set by the auth middleware.
func newTokenUsageTestContext(rawQuery string, userID int) *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/api/log/self/token-usage?"+rawQuery, nil)
	if userID > 0 {
		c.Set("id", userID)
	}
	return c
}

// TestParseTokenUsageQuerySelfFailsClosed: a self request without a session
// user id must be rejected. Returning a query with UserID 0 would skip the
// user filter and answer with every user's usage.
func TestParseTokenUsageQuerySelfFailsClosed(t *testing.T) {
	_, err := parseTokenUsageQuery(newTokenUsageTestContext("start_timestamp=1&end_timestamp=2&granularity=hour", 0), false)
	require.Error(t, err)
}

// TestParseTokenUsageQuerySelfIgnoresScopeParams: the self endpoint takes the
// user from the session, so user_id/username/channel in the query string must
// not widen or redirect the scope.
func TestParseTokenUsageQuerySelfIgnoresScopeParams(t *testing.T) {
	query, err := parseTokenUsageQuery(
		newTokenUsageTestContext("start_timestamp=1&end_timestamp=2&granularity=hour&user_id=99&username=someone&channel=3", 7),
		false,
	)
	require.NoError(t, err)
	assert.Equal(t, 7, query.UserID)
	assert.Empty(t, query.Username)
	assert.Zero(t, query.Channel)
	assert.False(t, query.IncludeChannels)
}

// TestParseTokenUsageQueryAdminKeepsFilters: the admin endpoint still accepts
// the user, channel and username filters and always requests the channel
// breakdown.
func TestParseTokenUsageQueryAdminKeepsFilters(t *testing.T) {
	query, err := parseTokenUsageQuery(
		newTokenUsageTestContext("start_timestamp=1&end_timestamp=2&granularity=hour&user_id=99&username=someone&channel=3&model_name=gpt-4", 7),
		true,
	)
	require.NoError(t, err)
	assert.Equal(t, 99, query.UserID)
	assert.Equal(t, "someone", query.Username)
	assert.Equal(t, 3, query.Channel)
	assert.Equal(t, "gpt-4", query.ModelName)
	assert.True(t, query.IncludeChannels)
}
