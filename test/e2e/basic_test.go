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
	"bytes"
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	api "github.com/pravega/zookeeper-operator/api/v1beta1"
	zk_e2eutil "github.com/pravega/zookeeper-operator/pkg/test/e2e/e2eutil"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
)

// Test create and recreate a Zookeeper cluster with the same name
var _ = Describe("Basic test controller", func() {
	Context("Check create/delete operations", func() {
		It("should create and recreate a Zookeeper cluster with the same name", func() {
			By("create Zookeeper cluster")
			defaultCluster := zk_e2eutil.NewDefaultCluster(testNamespace)
			defaultCluster.WithDefaults()
			defaultCluster.Status.Init()
			defaultCluster.Spec.Persistence.VolumeReclaimPolicy = "Delete"

			zk, err := zk_e2eutil.CreateCluster(logger, k8sClient, defaultCluster)
			Expect(err).NotTo(HaveOccurred())

			podSize := 3
			Expect(zk_e2eutil.WaitForClusterToBecomeReady(logger, k8sClient, defaultCluster, podSize)).NotTo(HaveOccurred())
			Expect(zk_e2eutil.CheckAdminService(logger, k8sClient, zk)).NotTo(HaveOccurred())
			checkAdminServerDisabled(zk)
			checkMetricsEndpoint(zk)

			By("delete created Zookeeper cluster")
			Expect(k8sClient.Delete(ctx, zk)).Should(Succeed())
			Expect(zk_e2eutil.WaitForClusterToTerminate(logger, k8sClient, zk)).NotTo(HaveOccurred())

			By("create Zookeeper cluster with the same name and explicit AdminServer opt-in")
			defaultCluster = zk_e2eutil.NewDefaultCluster(testNamespace)
			defaultCluster.Spec.Conf.AdditionalConfig = map[string]string{"admin.enableServer": "true"}
			defaultCluster.WithDefaults()
			defaultCluster.Status.Init()
			defaultCluster.Spec.Persistence.VolumeReclaimPolicy = "Delete"

			zk, err = zk_e2eutil.CreateCluster(logger, k8sClient, defaultCluster)
			Expect(err).NotTo(HaveOccurred())
			Expect(zk_e2eutil.WaitForClusterToBecomeReady(logger, k8sClient, defaultCluster, podSize)).NotTo(HaveOccurred())
			Expect(zk_e2eutil.CheckAdminService(logger, k8sClient, zk)).NotTo(HaveOccurred())
			checkAdminServerEnabled(zk)
			checkMetricsEndpoint(zk)

			By("delete created Zookeeper cluster")
			Expect(k8sClient.Delete(ctx, zk)).Should(Succeed())
			Expect(zk_e2eutil.WaitForClusterToTerminate(logger, k8sClient, zk)).NotTo(HaveOccurred())
		})
	})
})

func firstZooKeeperPod(z *api.ZookeeperCluster) corev1.Pod {
	pods, err := zk_e2eutil.GetPods(k8sClient, z)
	Expect(err).NotTo(HaveOccurred())
	Expect(pods.Items).NotTo(BeEmpty())
	return pods.Items[0]
}

func execZooKeeperCommand(z *api.ZookeeperCluster, podName string, command []string) (string, error) {
	req := clientset.CoreV1().RESTClient().Post().
		Resource("pods").
		Name(podName).
		Namespace(z.Namespace).
		SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: "zookeeper",
			Command:   command,
			Stdout:    true,
			Stderr:    true,
		}, scheme.ParameterCodec)
	executor, err := remotecommand.NewSPDYExecutor(cfg, "POST", req.URL())
	if err != nil {
		return "", err
	}
	var stdout, stderr bytes.Buffer
	err = executor.StreamWithContext(ctx, remotecommand.StreamOptions{
		Stdout: &stdout,
		Stderr: &stderr,
	})
	return stdout.String() + stderr.String(), err
}

func checkAdminServerDisabled(z *api.ZookeeperCluster) {
	pod := firstZooKeeperPod(z)
	configOutput, err := execZooKeeperCommand(z, pod.Name, []string{"cat", "/data/conf/zoo.cfg"})
	Expect(err).NotTo(HaveOccurred(), "read effective ZooKeeper configuration: %s", configOutput)
	Expect(configOutput).To(ContainSubstring("admin.enableServer=false\n"))
	versionOutput, err := execZooKeeperCommand(z, pod.Name, []string{"curl", "--version"})
	Expect(err).NotTo(HaveOccurred(), "curl is required for the AdminServer check: %s", versionOutput)
	output, err := execZooKeeperCommand(z, pod.Name, []string{
		"curl", "-sS", "--max-time", "2", "http://127.0.0.1:8080/commands/stat",
	})
	Expect(err).To(HaveOccurred(), "AdminServer unexpectedly answered on :8080: %s", output)
	Expect(output).To(Or(
		ContainSubstring("Connection refused"),
		ContainSubstring("Couldn't connect to server"),
	), "expected a refused AdminServer connection, got: %s", output)
}

func checkAdminServerEnabled(z *api.ZookeeperCluster) {
	pod := firstZooKeeperPod(z)
	configOutput, err := execZooKeeperCommand(z, pod.Name, []string{"cat", "/data/conf/zoo.cfg"})
	Expect(err).NotTo(HaveOccurred(), "read effective ZooKeeper configuration: %s", configOutput)
	Expect(configOutput).To(ContainSubstring("admin.enableServer=true\n"))
	port := z.ZookeeperPorts().AdminServer
	Expect(port).To(BeEquivalentTo(8080))
	var output string
	Eventually(func() error {
		var err error
		output, err = execZooKeeperCommand(z, pod.Name, []string{
			"curl", "-fsS", "--max-time", "5",
			fmt.Sprintf("http://127.0.0.1:%d/commands/stat", port),
		})
		return err
	}, "30s", "2s").Should(Succeed(), "AdminServer opt-in did not answer: %s", output)
	Expect(output).NotTo(BeEmpty())
}

func checkMetricsEndpoint(z *api.ZookeeperCluster) {
	pod := firstZooKeeperPod(z)
	port := z.ZookeeperPorts().Metrics
	Expect(port).To(BeEquivalentTo(7000))
	metricsURL := fmt.Sprintf("http://%s-headless.%s.svc.%s:%d/metrics",
		z.Name, z.Namespace, z.GetKubernetesClusterDomain(), port)
	var output string
	Eventually(func() error {
		var err error
		output, err = execZooKeeperCommand(z, pod.Name, []string{
			"curl", "-fsS", "--max-time", "5", metricsURL,
		})
		return err
	}, "30s", "2s").Should(Succeed(), "Prometheus metrics scrape failed: %s", output)
	Expect(output).To(ContainSubstring("# HELP"))
	Expect(output).To(ContainSubstring("# HELP outstanding_requests outstanding_requests"))
}
