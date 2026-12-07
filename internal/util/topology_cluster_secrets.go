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
	"fmt"

	corev1 "k8s.io/api/core/v1"

	"github.com/ceph/ceph-csi/internal/util/k8s"
)

// ProvisionerSecretsForCluster returns credentials for provisioner RPCs. Request
// secrets from the sidecar take precedence; otherwise secrets are read using the
// reference in the CSI config for the volume's cluster.
func ProvisionerSecretsForCluster(
	requestSecrets map[string]string,
	clusterID, driver string,
) (map[string]string, error) {
	if len(requestSecrets) > 0 {
		return requestSecrets, nil
	}

	cluster, err := readClusterInfo(CsiConfigFile, clusterID)
	if err != nil {
		return nil, err
	}

	ref := ProvisionerSecretRefFromCluster(cluster, driver)
	if ref == nil || ref.Name == "" {
		return nil, fmt.Errorf("no provisioner secret configured for cluster %q", clusterID)
	}

	secrets, err := k8s.GetSecret(ref.Name, ref.Namespace)
	if err != nil {
		return nil, fmt.Errorf("provisioner secret %s/%s for cluster %q: %w",
			ref.Namespace, ref.Name, clusterID, err)
	}
	if len(secrets) == 0 {
		return nil, fmt.Errorf("provisioner secret %s/%s for cluster %q is empty",
			ref.Namespace, ref.Name, clusterID)
	}

	return secrets, nil
}

// NodeStageSecretsForCluster resolves node-stage credentials for a volume.
func NodeStageSecretsForCluster(
	requestSecrets map[string]string,
	clusterID, driver string,
	volumeContext map[string]string,
) (map[string]string, error) {
	if len(requestSecrets) > 0 {
		return requestSecrets, nil
	}

	cluster, err := readClusterInfo(CsiConfigFile, clusterID)
	if err != nil {
		return nil, err
	}

	var ref *corev1.SecretReference
	if configRef := NodeStageSecretRefFromCluster(cluster, driver); configRef != nil && configRef.Name != "" {
		ref = configRef
	} else if volumeContext != nil {
		name := volumeContext["csi.storage.k8s.io/node-stage-secret-name"]
		ns := volumeContext["csi.storage.k8s.io/node-stage-secret-namespace"]
		if name != "" {
			ref = &corev1.SecretReference{Name: name, Namespace: ns}
		}
	}
	if ref == nil || ref.Name == "" {
		return nil, fmt.Errorf("no node-stage secret configured for cluster %q", clusterID)
	}

	secrets, err := k8s.GetSecret(ref.Name, ref.Namespace)
	if err != nil {
		return nil, fmt.Errorf("node-stage secret %s/%s for cluster %q: %w",
			ref.Namespace, ref.Name, clusterID, err)
	}
	if len(secrets) == 0 {
		return nil, fmt.Errorf("node-stage secret %s/%s for cluster %q is empty",
			ref.Namespace, ref.Name, clusterID)
	}

	return secrets, nil
}