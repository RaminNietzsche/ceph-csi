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
	"os"
	"path/filepath"
	"testing"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"github.com/stretchr/testify/require"
)

func writeTopologyConfig(t *testing.T, dir string, body string) string {
	t.Helper()
	path := filepath.Join(dir, "config.json")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))

	return path
}

func TestSelectClusterByTopologyFirstPreferredOnly(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := writeTopologyConfig(t, dir, `[
  {"clusterID":"a","topologyID":"zones","topologyDomainLabels":{"zone":"zone-a"},"monitors":["m1"]},
  {"clusterID":"b","topologyID":"zones","topologyDomainLabels":{"zone":"zone-b"},"monitors":["m2"]}
]`)
	req := &csi.TopologyRequirement{
		Preferred: []*csi.Topology{
			{Segments: map[string]string{"topology.rbd.csi.ceph.com/zone": "zone-c"}},
			{Segments: map[string]string{"topology.rbd.csi.ceph.com/zone": "zone-b"}},
		},
		Requisite: []*csi.Topology{
			{Segments: map[string]string{"topology.rbd.csi.ceph.com/zone": "zone-c"}},
			{Segments: map[string]string{"topology.rbd.csi.ceph.com/zone": "zone-b"}},
		},
	}
	_, err := SelectClusterByTopology(cfg, "zones", DriverKindRBD, req)
	require.Error(t, err)
	require.Contains(t, err.Error(), "zone-c")
	require.NotContains(t, err.Error(), "cluster \"b\"")
}

func TestSelectClusterByTopologyTC11NoFallthrough(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := writeTopologyConfig(t, dir, `[
  {"clusterID":"only-b","topologyID":"zones","topologyDomainLabels":{"zone":"zone-b"},"monitors":["m2"]}
]`)
	req := &csi.TopologyRequirement{
		Preferred: []*csi.Topology{
			{Segments: map[string]string{"topology.rbd.csi.ceph.com/zone": "zone-c"}},
			{Segments: map[string]string{"topology.rbd.csi.ceph.com/zone": "zone-b"}},
		},
	}
	_, err := SelectClusterByTopology(cfg, "zones", DriverKindRBD, req)
	require.Error(t, err)
	require.Contains(t, err.Error(), "no Ceph cluster")
}

func TestSelectClusterByTopologyMatch(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := writeTopologyConfig(t, dir, `[
  {"clusterID":"a","topologyID":"zones","topologyDomainLabels":[{"zone":"zone-a"},{"zone":"zone-c"}],"monitors":["m1"]}
]`)
	req := &csi.TopologyRequirement{
		Preferred: []*csi.Topology{
			{Segments: map[string]string{"topology.cephfs.csi.ceph.com/zone": "zone-c"}},
		},
	}
	selected, err := SelectClusterByTopology(cfg, "zones", DriverKindCephFS, req)
	require.NoError(t, err)
	require.Equal(t, "a", selected.Cluster.ClusterID)
	require.Len(t, selected.AccessibleTopologies, 2)
}

func TestValidateTopologyStorageClassParameters(t *testing.T) {
	t.Parallel()
	err := ValidateTopologyStorageClassParameters(map[string]string{
		"clusterID":  "x",
		"topologyID": "zones",
	})
	require.Error(t, err)
}