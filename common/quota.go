// LOCAL-ONLY: 本地保留的信任额度入口（上游 2035a82ae 将其取代为
// setting/operation_setting quota_setting.TrustQuotaUSD 配置化；本地
// BillingSession.shouldTrust 仍读 common.GetTrustQuota()，两者并存）。
package common

func GetTrustQuota() int {
	return int(10 * QuotaPerUnit)
}
