package model

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNormalizeUserDisplayNameTrimsAndTruncatesByRune(t *testing.T) {
	longName := "  " + strings.Repeat("名", UserDisplayNameMaxLength+1) + "  "

	got := NormalizeUserDisplayName(longName, "fallback")

	require.Equal(t, strings.Repeat("名", UserDisplayNameMaxLength), got)
}

func TestNormalizeUserDisplayNameUsesFallbackWhenProviderNameIsBlank(t *testing.T) {
	require.Equal(t, "Provider User", NormalizeUserDisplayName("  ", " Provider User "))
}
