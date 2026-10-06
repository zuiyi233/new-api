// LOCAL-ONLY: wallet 令牌数饱和换算防溢出（2026-09-10)
package common

// NormalizeTokenCount prevents provider-reported token values from creating a
// negative charge or exceeding the int32 quota storage boundary.
func NormalizeTokenCount(value int) int {
	if value <= 0 {
		return 0
	}
	if value >= MaxQuota {
		return MaxQuota
	}
	return value
}

// SaturatingTokenSum adds provider token fields without allowing int overflow
// or a result above the quota column boundary.
func SaturatingTokenSum(values ...int) int {
	total := 0
	for _, value := range values {
		value = NormalizeTokenCount(value)
		if value > MaxQuota-total {
			return MaxQuota
		}
		total += value
	}
	return total
}
