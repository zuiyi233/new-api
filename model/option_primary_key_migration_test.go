package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// LOCAL-ADAPT: upstream 4fc9d1f1f — 去重 last-wins 语义回归。
func TestDedupeOptionRowsLastWins(t *testing.T) {
	rows := []Option{
		{Key: "a", Value: "1"},
		{Key: "b", Value: "x"},
		{Key: "a", Value: "2"},
		{Key: "", Value: "skipped"},
		{Key: "a", Value: "2"},
	}
	deduped, skipped := dedupeOptionRows(rows)
	assert.Equal(t, 1, skipped)
	assert.Len(t, deduped, 2)
	assert.Equal(t, Option{Key: "a", Value: "2"}, deduped[0])
	assert.Equal(t, Option{Key: "b", Value: "x"}, deduped[1])
	assert.True(t, optionSafeIdent("options_legacy_123"))
	assert.True(t, optionSafeIdent(optionPrimaryKeyTmpTable))
	assert.False(t, optionSafeIdent("options; DROP TABLE options"))
	assert.False(t, optionSafeIdent(""))
}
