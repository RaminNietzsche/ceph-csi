/*
Copyright 2026 The Ceph-CSI Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package util

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/ceph/ceph-csi/api/deploy/kubernetes"
	"github.com/container-storage-interface/spec/lib/go/csi"
	corev1 "k8s.io/api/core/v1"
)

const (
	// TopologyIDKey names the StorageClass parameter that selects a topology group.
	TopologyIDKey = "topologyID"

	// DriverKindRBD is used when resolving per-driver options from the config.
	DriverKindRBD = "rbd"
	// DriverKindCephFS is used when resolving per-driver options from the config.
	DriverKindCephFS = "cephfs"
)

// SelectedClusterInfo carries a config entry chosen by topology plus derived CSI
// accessible topology segments for the calling driver.
type SelectedClusterInfo struct {
	Cluster kubernetes.ClusterInfo
	// AccessibleTopologies lists every zone (segment map) the cluster serves.
	AccessibleTopologies []map[string]string
}

// HasTopologyIDParameter reports whether options use topology-aware provisioning.
func HasTopologyIDParameter(options map[string]string) bool {
	v, ok := options[TopologyIDKey]
	return ok && v != ""
}

// ValidateTopologyStorageClassParameters rejects invalid combinations of
// clusterID and topologyID in StorageClass parameters.
func ValidateTopologyStorageClassParameters(options map[string]string) error {
	hasTopology := HasTopologyIDParameter(options)
	clusterID, hasCluster := options[ClusterIDKey]
	if hasTopology && hasCluster && clusterID != "" {
		return fmt.Errorf("cannot set both %q and %q in StorageClass parameters", ClusterIDKey, TopologyIDKey)
	}
	if hasTopology && hasCluster && clusterID == "" {
		return fmt.Errorf("cannot set empty %q together with %q", ClusterIDKey, TopologyIDKey)
	}

	if _, ok := options["topologyConstrainedPools"]; ok && hasTopology {
		return fmt.Errorf("cannot combine %q with %q", TopologyIDKey, "topologyConstrainedPools")
	}

	return nil
}

// ValidateTopologyCreateRequirements ensures topology classes receive scheduler
// topology from the external-provisioner (WaitForFirstConsumer).
func ValidateTopologyCreateRequirements(options map[string]string, topologyReq *csi.TopologyRequirement) error {
	if !HasTopologyIDParameter(options) {
		return nil
	}
	if topologyReq == nil {
		return fmt.Errorf(
			"%q requires volumeBindingMode WaitForFirstConsumer (no accessibility requirements in request)",
			TopologyIDKey)
	}

	return nil
}

func readAllClusterInfos(pathToConfig string) ([]kubernetes.ClusterInfo, error) {
	var config []kubernetes.ClusterInfo

	// #nosec
	content, err := os.ReadFile(pathToConfig)
	if err != nil {
		return nil, fmt.Errorf("error reading CSI config file %q: %w", pathToConfig, err)
	}

	err = json.Unmarshal(content, &config)
	if err != nil {
		return nil, fmt.Errorf("unmarshal failed (%w), raw buffer response: %s", err, string(content))
	}

	return config, nil
}

// SelectClusterByTopology picks the ConfigMap cluster entry for a topologyID
// using only the first Preferred topology entry (delayed binding), fixing
// wrong-zone binding when other zones appear later in Preferred (TC-11).
func SelectClusterByTopology(
	pathToConfig, topologyID, driverName string,
	topologyReq *csi.TopologyRequirement,
) (*SelectedClusterInfo, error) {
	if topologyReq == nil {
		return nil, fmt.Errorf("topology requirements are nil, cannot select cluster")
	}

	allClusters, err := readAllClusterInfos(pathToConfig)
	if err != nil {
		return nil, err
	}

	var candidates []kubernetes.ClusterInfo
	for i := range allClusters {
		if allClusters[i].TopologyID == topologyID {
			candidates = append(candidates, allClusters[i])
		}
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("no Ceph cluster with topologyID %q in CSI config %q", topologyID, pathToConfig)
	}

	target := firstRequestedTopology(topologyReq)
	if target == nil {
		return nil, fmt.Errorf(
			"no topology in accessibility requirements for topologyID %q", topologyID)
	}

	matches := matchingClusters(candidates, target)
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf(
			"no Ceph cluster with topologyID %q serves topology %s",
			topologyID, formatTopologyDomains(target))
	case 1:
		selected := matches[0]
		accessible, err := accessibleTopologiesForCluster(&selected, driverName)
		if err != nil {
			return nil, err
		}

		return &SelectedClusterInfo{
			Cluster:                selected,
			AccessibleTopologies: accessible,
		}, nil
	default:
		ids := make([]string, len(matches))
		for i := range matches {
			ids[i] = matches[i].ClusterID
		}

		return nil, fmt.Errorf(
			"topologyID %q matches multiple clusters %v for topology %s (config error)",
			topologyID, ids, formatTopologyDomains(target))
	}
}

func firstRequestedTopology(topologyReq *csi.TopologyRequirement) map[string]string {
	preferred := topologyReq.GetPreferred()
	if len(preferred) > 0 {
		return domainMapFromCSI(preferred[0])
	}
	requisite := topologyReq.GetRequisite()
	if len(requisite) == 1 {
		return domainMapFromCSI(requisite[0])
	}

	return nil
}

func domainMapFromCSI(topology *csi.Topology) map[string]string {
	if topology == nil {
		return nil
	}
	domainMap := make(map[string]string)
	for domainKey, value := range topology.GetSegments() {
		domainIdx := strings.IndexRune(domainKey, '/')
		if domainIdx >= 0 && domainIdx+1 < len(domainKey) {
			domainMap[domainKey[domainIdx+1:]] = value
		} else {
			domainMap[domainKey] = value
		}
	}

	return domainMap
}

func matchingClusters(candidates []kubernetes.ClusterInfo, requestDomains map[string]string) []kubernetes.ClusterInfo {
	var matches []kubernetes.ClusterInfo
	for i := range candidates {
		if clusterServesTopology(&candidates[i], requestDomains) {
			matches = append(matches, candidates[i])
		}
	}

	return matches
}

func clusterServesTopology(cluster *kubernetes.ClusterInfo, requestDomains map[string]string) bool {
	for _, alt := range cluster.TopologyDomainLabels {
		if topologyAlternativeMatches(alt, requestDomains) {
			return true
		}
	}

	return false
}

func topologyAlternativeMatches(alt, requestDomains map[string]string) bool {
	if len(alt) == 0 {
		return false
	}
	for label, value := range alt {
		reqValue, ok := requestDomains[label]
		if !ok || reqValue != value {
			return false
		}
	}

	return true
}

func accessibleTopologiesForCluster(cluster *kubernetes.ClusterInfo, driverName string) ([]map[string]string, error) {
	if len(cluster.TopologyDomainLabels) == 0 {
		return nil, fmt.Errorf("cluster %q has no topologyDomainLabels", cluster.ClusterID)
	}
	prefix := strings.ToLower("topology." + driverName)
	out := make([]map[string]string, 0, len(cluster.TopologyDomainLabels))
	for _, alt := range cluster.TopologyDomainLabels {
		segments := make(map[string]string, len(alt))
		for label, value := range alt {
			segments[prefix+"/"+label] = value
		}
		out = append(out, segments)
	}

	return out, nil
}

func formatTopologyDomains(domains map[string]string) string {
	pairs := make([]string, 0, len(domains))
	for k, v := range domains {
		pairs = append(pairs, fmt.Sprintf("%s=%s", k, v))
	}

	return "{" + strings.Join(pairs, ",") + "}"
}

// ValidateRestoreClusterMatch fails when a restore/clone targets a different
// cluster than the source volume or snapshot.
func ValidateRestoreClusterMatch(selectedClusterID, sourceClusterID string) error {
	if selectedClusterID == "" || sourceClusterID == "" {
		return nil
	}
	if selectedClusterID != sourceClusterID {
		return fmt.Errorf(
			"source is in cluster %q; selected cluster for requested topology is %q",
			sourceClusterID, selectedClusterID)
	}

	return nil
}

// ProvisionerSecretRefFromCluster returns the provisioner secret reference for
// the given driver from the cluster config entry.
func ProvisionerSecretRefFromCluster(cluster *kubernetes.ClusterInfo, driver string) *corev1.SecretReference {
	switch driver {
	case DriverKindCephFS:
		if cluster.CephFS.ProvisionerSecretRef.Name != "" {
			return &cluster.CephFS.ProvisionerSecretRef
		}
	case DriverKindRBD:
		if cluster.RBD.ProvisionerSecretRef.Name != "" {
			return &cluster.RBD.ProvisionerSecretRef
		}
	}

	return nil
}

// NodeStageSecretRefFromCluster returns the node-stage secret reference for the
// given driver from the cluster config entry.
func NodeStageSecretRefFromCluster(cluster *kubernetes.ClusterInfo, driver string) *corev1.SecretReference {
	switch driver {
	case DriverKindCephFS:
		if cluster.CephFS.NodeStageSecretRef.Name != "" {
			return &cluster.CephFS.NodeStageSecretRef
		}
	case DriverKindRBD:
		if cluster.RBD.NodeStageSecretRef.Name != "" {
			return &cluster.RBD.NodeStageSecretRef
		}
	}

	return nil
}

// PoolFromClusterConfig returns pool/dataPool overrides when topologyID is used.
func PoolFromClusterConfig(cluster *kubernetes.ClusterInfo, driver string) (pool, dataPool string) {
	switch driver {
	case DriverKindCephFS:
		return cluster.CephFS.Pool, ""
	case DriverKindRBD:
		return cluster.RBD.Pool, cluster.RBD.DataPool
	default:
		return "", ""
	}
}

// FsNameFromClusterConfig returns fsName override for CephFS topology classes.
func FsNameFromClusterConfig(cluster *kubernetes.ClusterInfo) string {
	return cluster.CephFS.FsName
}
