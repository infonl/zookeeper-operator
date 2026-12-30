/**
 * Copyright (c) 2018 Dell Inc., or its subsidiaries. All Rights Reserved.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 */

package e2e

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	api "github.com/pravega/zookeeper-operator/api/v1beta1"
	zk_e2eutil "github.com/pravega/zookeeper-operator/pkg/test/e2e/e2eutil"
	"time"
)

// Test create and recreate a Zookeeper cluster with the same name.
//
// This spec and "Upgrade and pod deletion across clusters" below used to be one
// spec. It was the slowest E2E shard by a wide margin (~17 min against 7-13 for
// the others), so it set the wall time of every CI run. Each half still runs
// its operations while other clusters exist in the namespace.
var _ = Describe("Operations with multiple cluster", func() {
	Context("Perform create, scale, delete and recreate operations on 3 clusters", func() {
		It("should create cluster several clusters", func() {

			// A default zookeeper cluster should have 3 replicas
			podSize := 3

			clusters := make([]*api.ZookeeperCluster, 0, 3)
			for _, name := range []string{"zk1", "zk2", "zk3"} {
				defaultCluster := zk_e2eutil.NewDefaultCluster(testNamespace)

				defaultCluster.WithDefaults()
				defaultCluster.Status.Init()
				defaultCluster.ObjectMeta.Name = name
				defaultCluster.Spec.Persistence.VolumeReclaimPolicy = "Delete"

				zk, err := zk_e2eutil.CreateCluster(logger, k8sClient, defaultCluster)
				Expect(err).NotTo(HaveOccurred())
				clusters = append(clusters, zk)
			}

			// Submit every CR before waiting so the operator reconciles all three
			// ensembles concurrently. Waiting for each one first serialized most
			// of this shard without adding coverage.
			for _, zk := range clusters {
				Expect(zk_e2eutil.WaitForClusterToBecomeReady(logger, k8sClient, zk, podSize)).NotTo(HaveOccurred())
			}

			// This is to get the latest zk cluster object
			zk1, err := zk_e2eutil.GetCluster(logger, k8sClient, clusters[0])
			Expect(err).NotTo(HaveOccurred())

			// scale up the replicas in first cluster
			zk1.Spec.Replicas = 5
			podSize = 5

			Expect(zk_e2eutil.UpdateCluster(logger, k8sClient, zk1)).NotTo(HaveOccurred())

			Expect(zk_e2eutil.WaitForClusterToBecomeReady(logger, k8sClient, zk1, podSize)).NotTo(HaveOccurred())

			zk1, err = zk_e2eutil.GetCluster(logger, k8sClient, zk1)
			Expect(err).NotTo(HaveOccurred())

			//scale down the replicas back to 3
			zk1.Spec.Replicas = 3
			podSize = 3

			Expect(zk_e2eutil.UpdateCluster(logger, k8sClient, zk1)).NotTo(HaveOccurred())

			Expect(zk_e2eutil.WaitForClusterToBecomeReady(logger, k8sClient, zk1, podSize)).NotTo(HaveOccurred())

			// Delete all three CRs before waiting as well; termination then
			// proceeds concurrently while each cluster's own pods/PVCs are still
			// checked independently by label selector.
			for _, zk := range clusters {
				Expect(zk_e2eutil.DeleteCluster(logger, k8sClient, zk)).NotTo(HaveOccurred())
			}
			for _, zk := range clusters {
				Expect(zk_e2eutil.WaitForClusterToTerminate(logger, k8sClient, zk)).NotTo(HaveOccurred())
			}

			//Recreating cluster with same name
			defaultCluster := zk_e2eutil.NewDefaultCluster(testNamespace)
			defaultCluster.WithDefaults()
			defaultCluster.Status.Init()
			defaultCluster.ObjectMeta.Name = "zk1"
			defaultCluster.Spec.Persistence.VolumeReclaimPolicy = "Delete"

			zk1, err = zk_e2eutil.CreateCluster(logger, k8sClient, defaultCluster)
			Expect(err).NotTo(HaveOccurred())

			Expect(zk_e2eutil.WaitForClusterToBecomeReady(logger, k8sClient, zk1, podSize)).NotTo(HaveOccurred())

			Expect(zk_e2eutil.DeleteCluster(logger, k8sClient, zk1)).NotTo(HaveOccurred())
			Expect(zk_e2eutil.WaitForClusterToTerminate(logger, k8sClient, zk1)).NotTo(HaveOccurred())
		})
	})
})

// Test an image upgrade on one cluster and deletion of all pods on another,
// with both clusters in the same namespace.
var _ = Describe("Upgrade and pod deletion across clusters", func() {
	Context("Upgrade one cluster and delete the pods of another", func() {
		It("should upgrade one cluster and recover the other", func() {

			// A default zookeeper cluster should have 3 replicas
			podSize := 3

			defaultCluster := zk_e2eutil.NewDefaultCluster(testNamespace)

			defaultCluster.WithDefaults()
			defaultCluster.Status.Init()
			defaultCluster.Spec.Persistence.VolumeReclaimPolicy = "Delete"
			defaultCluster.ObjectMeta.Name = "zk2"
			// The supported migration path: upstream pravega 0.2.15 (the last
			// upstream release; older images keep zu.jar in /root and cannot
			// run as the non-root default) -> this fork's image.
			initialVersion := "0.2.15"
			upgradeVersion := "0.2.16-rc.2"
			upgradeRepository := "ghcr.io/infonl/zookeeper"
			defaultCluster.Spec.Image = api.ContainerImage{
				Repository: "pravega/zookeeper",
				Tag:        initialVersion,
			}
			zk2, err := zk_e2eutil.CreateCluster(logger, k8sClient, defaultCluster)
			Expect(err).NotTo(HaveOccurred())

			Expect(zk_e2eutil.WaitForClusterToBecomeReady(logger, k8sClient, zk2, podSize)).NotTo(HaveOccurred())

			// This is to get the latest Zookeeper cluster object
			zk2, err = zk_e2eutil.GetCluster(logger, k8sClient, zk2)
			Expect(err).NotTo(HaveOccurred())
			Expect(zk2.Status.CurrentVersion).To(Equal(initialVersion))

			defaultCluster = zk_e2eutil.NewDefaultCluster(testNamespace)

			defaultCluster.WithDefaults()
			defaultCluster.Status.Init()
			defaultCluster.ObjectMeta.Name = "zk3"
			defaultCluster.Spec.Persistence.VolumeReclaimPolicy = "Delete"

			zk3, err := zk_e2eutil.CreateCluster(logger, k8sClient, defaultCluster)
			Expect(err).NotTo(HaveOccurred())

			Expect(zk_e2eutil.WaitForClusterToBecomeReady(logger, k8sClient, zk3, podSize)).NotTo(HaveOccurred())

			// This is to get the latest Zookeeper cluster object
			zk2, err = zk_e2eutil.GetCluster(logger, k8sClient, zk2)
			Expect(err).NotTo(HaveOccurred())

			//upgrade the image in second Cluster
			zk2.Spec.Image.Repository = upgradeRepository
			zk2.Spec.Image.Tag = upgradeVersion

			Expect(zk_e2eutil.UpdateCluster(logger, k8sClient, zk2)).NotTo(HaveOccurred())

			Expect(zk_e2eutil.WaitForClusterToUpgrade(logger, k8sClient, zk2, upgradeVersion)).NotTo(HaveOccurred())

			// This is to get the latest Zookeeper cluster object
			zk2, err = zk_e2eutil.GetCluster(logger, k8sClient, zk2)
			Expect(err).NotTo(HaveOccurred())

			Expect(zk2.Spec.Image.Tag).To(Equal(upgradeVersion))
			Expect(zk2.Status.CurrentVersion).To(Equal(upgradeVersion))
			Expect(zk2.Status.TargetVersion).To(Equal(""))

			// This is to get the latest zk cluster object
			zk3, err = zk_e2eutil.GetCluster(logger, k8sClient, zk3)
			Expect(err).NotTo(HaveOccurred())

			//Delete all pods in the 3rd Cluster
			podDeleteCount := 3
			Expect(zk_e2eutil.DeletePods(logger, k8sClient, zk3, podDeleteCount)).NotTo(HaveOccurred())

			time.Sleep(60 * time.Second)
			Expect(zk_e2eutil.WaitForClusterToBecomeReady(logger, k8sClient, zk3, podSize)).NotTo(HaveOccurred())

			Expect(zk_e2eutil.DeleteCluster(logger, k8sClient, zk2)).NotTo(HaveOccurred())

			Expect(zk_e2eutil.WaitForClusterToTerminate(logger, k8sClient, zk2)).NotTo(HaveOccurred())

			Expect(zk_e2eutil.DeleteCluster(logger, k8sClient, zk3)).NotTo(HaveOccurred())

			Expect(zk_e2eutil.WaitForClusterToTerminate(logger, k8sClient, zk3)).NotTo(HaveOccurred())
		})
	})
})
