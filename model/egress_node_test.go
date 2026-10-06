package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupEgressNodeTestDB(t *testing.T) {
	t.Helper()
	originalDB := DB
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&EgressNode{}))
	DB = db
	t.Cleanup(func() {
		DB = originalDB
	})
}

func TestCurrentEgressNodeIDFallsBackToHostname(t *testing.T) {
	originalNodeName := common.NodeName
	originalHostname := egressHostname
	common.NodeName = ""
	egressHostname = func() (string, error) {
		return "newapi-prod-161.local", nil
	}
	t.Cleanup(func() {
		common.NodeName = originalNodeName
		egressHostname = originalHostname
	})

	require.Equal(t, "newapi-prod-161-local", CurrentEgressNodeID())
}

func TestRegisterCurrentEgressNodeHeartbeatUsesHostnameWhenNodeNameMissing(t *testing.T) {
	setupEgressNodeTestDB(t)
	originalNodeName := common.NodeName
	originalIsMaster := common.IsMasterNode
	originalHostname := egressHostname
	common.NodeName = ""
	common.IsMasterNode = false
	egressHostname = func() (string, error) {
		return "newapi-prod-162", nil
	}
	t.Cleanup(func() {
		common.NodeName = originalNodeName
		common.IsMasterNode = originalIsMaster
		egressHostname = originalHostname
	})

	require.NoError(t, RegisterCurrentEgressNodeHeartbeat())

	node, err := GetEgressNodeByID("newapi-prod-162")
	require.NoError(t, err)
	require.Equal(t, "newapi-prod-162", node.Id)
	require.Equal(t, "newapi-prod-162", node.Name)
	require.Equal(t, "newapi-prod-162", node.ClusterNodeName)
	require.Equal(t, EgressNodeSourceAutoDiscovered, node.Source)
	require.Equal(t, EgressNodeRoleSlave, node.ClusterRole)
	require.Greater(t, node.LastSeenAt, int64(0))
}

func TestRegisterCurrentEgressNodeHeartbeatPreservesProbeState(t *testing.T) {
	setupEgressNodeTestDB(t)
	originalNodeName := common.NodeName
	originalIsMaster := common.IsMasterNode
	originalHostname := egressHostname
	common.NodeName = ""
	common.IsMasterNode = false
	egressHostname = func() (string, error) {
		return "newapi-prod-us", nil
	}
	t.Cleanup(func() {
		common.NodeName = originalNodeName
		common.IsMasterNode = originalIsMaster
		egressHostname = originalHostname
	})

	require.NoError(t, SaveEgressNode(&EgressNode{
		Id:                  "newapi-prod-us",
		Name:                "US",
		Source:              EgressNodeSourceAutoDiscovered,
		ClusterNodeName:     "newapi-prod-us",
		ClusterRole:         EgressNodeRoleSlave,
		LastSeenAt:          common.GetTimestamp() - 30,
		DetectedPublicIp:    "38.55.132.190",
		LastProbeAt:         common.GetTimestamp() - 10,
		LastProbeSuccess:    true,
		LastProbeStatusCode: 200,
		Enabled:             true,
		Weight:              100,
		StickyAllowed:       true,
		CreatedAt:           1,
	}))

	require.NoError(t, RegisterCurrentEgressNodeHeartbeat())

	node, err := GetEgressNodeByID("newapi-prod-us")
	require.NoError(t, err)
	require.Equal(t, "38.55.132.190", node.DetectedPublicIp)
	require.True(t, node.LastProbeSuccess)
	require.Equal(t, 200, node.LastProbeStatusCode)
	require.Greater(t, node.LastSeenAt, common.GetTimestamp()-5)
}

func TestRegisterCurrentEgressNodeHeartbeatImportsExtraProxyNodes(t *testing.T) {
	setupEgressNodeTestDB(t)
	originalNodeName := common.NodeName
	originalIsMaster := common.IsMasterNode
	common.NodeName = "161"
	common.IsMasterNode = true
	t.Cleanup(func() {
		common.NodeName = originalNodeName
		common.IsMasterNode = originalIsMaster
	})
	t.Setenv(egressExtraNodesEnv, `[
		{
			"id": "161-telecom",
			"name": "161 电信出口",
			"region": "电信",
			"allowed_cluster_node_names": ["161", "162", "31"],
			"proxy_url": "http://172.22.22.161:18081",
			"weight": 60,
			"notes": "dynamic public IP"
		},
		{
			"id": "161-unicom",
			"name": "161 联通出口",
			"region": "联通",
			"proxy_url": "http://172.22.22.161:18082",
			"weight": 40,
			"sticky_allowed": false
		}
	]`)

	require.NoError(t, RegisterCurrentEgressNodeHeartbeat())

	directNode, err := GetEgressNodeByID("161")
	require.NoError(t, err)
	require.Equal(t, EgressNodeSourceAutoDiscovered, directNode.Source)

	telecom, err := GetEgressNodeByID("161-telecom")
	require.NoError(t, err)
	require.Equal(t, EgressNodeSourceImported, telecom.Source)
	require.Equal(t, "161 电信出口", telecom.Name)
	require.Equal(t, "电信", telecom.Region)
	require.Equal(t, "161", telecom.ClusterNodeName)
	require.Equal(t, EgressNodeRoleMaster, telecom.ClusterRole)
	require.Equal(t, "161,162,31", telecom.AllowedClusterNodeNames)
	require.Equal(t, "http://172.22.22.161:18081", telecom.ProxyUrl)
	require.Equal(t, 60, telecom.Weight)
	require.True(t, telecom.Enabled)
	require.True(t, telecom.StickyAllowed)
	require.Greater(t, telecom.LastSeenAt, int64(0))

	unicom, err := GetEgressNodeByID("161-unicom")
	require.NoError(t, err)
	require.Equal(t, "http://172.22.22.161:18082", unicom.ProxyUrl)
	require.Equal(t, 40, unicom.Weight)
	require.False(t, unicom.StickyAllowed)
}

func TestRegisterExtraEgressNodesFromEnvPreservesProbeState(t *testing.T) {
	setupEgressNodeTestDB(t)
	t.Setenv(egressExtraNodesEnv, `[{"id":"local-telecom","proxy_url":"http://172.22.22.161:18081","weight":100}]`)
	require.NoError(t, SaveEgressNode(&EgressNode{
		Id:                  "local-telecom",
		Name:                "Local Telecom",
		Source:              EgressNodeSourceManual,
		DetectedPublicIp:    "113.13.74.16",
		LastProbeAt:         common.GetTimestamp() - 10,
		LastProbeSuccess:    true,
		LastProbeStatusCode: 200,
		Enabled:             true,
		Weight:              10,
		StickyAllowed:       true,
		CreatedAt:           1,
	}))

	require.NoError(t, RegisterExtraEgressNodesFromEnv())

	node, err := GetEgressNodeByID("local-telecom")
	require.NoError(t, err)
	require.Equal(t, EgressNodeSourceImported, node.Source)
	require.Equal(t, "113.13.74.16", node.DetectedPublicIp)
	require.True(t, node.LastProbeSuccess)
	require.Equal(t, 200, node.LastProbeStatusCode)
	require.Equal(t, 100, node.Weight)
	require.Equal(t, int64(1), node.CreatedAt)
}
