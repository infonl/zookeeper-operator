/**
 * Copyright (c) 2018 Dell Inc., or its subsidiaries. All Rights Reserved.
 *
 * Licensed under the Apache License, Version 2.0 (&the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 */

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	zkConfig "github.com/pravega/zookeeper-operator/pkg/controller/config"
	"github.com/pravega/zookeeper-operator/pkg/utils"
	"github.com/pravega/zookeeper-operator/pkg/version"
	zkClient "github.com/pravega/zookeeper-operator/pkg/zk"
	"github.com/sirupsen/logrus"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	apimachineryruntime "k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	_ "k8s.io/client-go/plugin/pkg/client/auth/gcp"
	_ "k8s.io/client-go/plugin/pkg/client/auth/oidc"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/controller-runtime/pkg/client/config"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	api "github.com/pravega/zookeeper-operator/api/v1beta1"
	"github.com/pravega/zookeeper-operator/controllers"
	// +kubebuilder:scaffold:imports
)

var (
	log         = ctrl.Log.WithName("cmd")
	versionFlag bool
	scheme      = apimachineryruntime.NewScheme()
)

func init() {
	flag.BoolVar(&versionFlag, "version", false, "Show version and quit")
	flag.BoolVar(&zkConfig.DisableFinalizer, "disableFinalizer", false,
		"Disable finalizers for zookeeperclusters. Use this flag with awareness of the consequences")
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(api.AddToScheme(scheme))
}

func printVersion() {
	log.Info(fmt.Sprintf("zookeeper-operator Version: %v", version.Version))
	log.Info(fmt.Sprintf("Git SHA: %s", version.GitSHA))
	log.Info(fmt.Sprintf("Go Version: %s", runtime.Version()))
	log.Info(fmt.Sprintf("Go OS/Arch: %s/%s", runtime.GOOS, runtime.GOARCH))
}

func main() {
	var metricsAddr, healthProbeAddr string
	flag.StringVar(&metricsAddr, "metrics-bind-address", "127.0.0.1:6000", "The address the metric endpoint binds to.")
	flag.StringVar(&healthProbeAddr, "health-probe-bind-address", ":8081", "The address the health and readiness endpoints bind to.")
	flag.Parse()

	ctrl.SetLogger(zap.New(zap.UseDevMode(false)))

	namespaces, err := getWatchNamespace()
	if err != nil {
		log.Error(err, "unable to get WatchNamespace, "+
			"the manager will watch and manage resources in all namespaces")
	}

	printVersion()

	if versionFlag {
		os.Exit(0)
	}

	if zkConfig.DisableFinalizer {
		logrus.Warn("----- Running with finalizer disabled. -----")
	}

	//When operator is started to watch resources in a specific set of namespaces, we use the MultiNamespacedCacheBuilder cache.
	//In this scenario, it is also suggested to restrict the provided authorization to this namespace by replacing the default
	//ClusterRole and ClusterRoleBinding to Role and RoleBinding respectively
	//For further information see the kubernetes documentation about
	//Using [RBAC Authorization](https://kubernetes.io/docs/reference/access-authn-authz/rbac/).
	managerNamespaces := []string{}
	if namespaces != "" {
		ns := strings.Split(namespaces, ",")
		for i := range ns {
			ns[i] = strings.TrimSpace(ns[i])
		}
		managerNamespaces = ns
	}

	// Get a config to talk to the apiserver
	cfg, err := config.GetConfig()
	if err != nil {
		logrus.Fatal(err)
	}

	operatorNs, err := GetOperatorNamespace()
	if err != nil {
		log.Error(err, "failed to get operator namespace")
		os.Exit(1)
	}

	// Become the leader before proceeding
	err = utils.BecomeLeader(context.TODO(), cfg, "zookeeper-operator-lock", operatorNs)
	if err != nil {
		log.Error(err, "")
		os.Exit(1)
	}

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:                 scheme,
		Cache:                  cache.Options{Namespaces: managerNamespaces},
		MetricsBindAddress:     metricsAddr,
		HealthProbeBindAddress: healthProbeAddr,
		MapperProvider:         discoveryMapperProvider,
	})
	if err != nil {
		log.Error(err, "unable to start manager")
		os.Exit(1)
	}

	if err = (&controllers.ZookeeperClusterReconciler{
		Client:   mgr.GetClient(),
		Log:      ctrl.Log.WithName("controllers").WithName("ZookeeperCluster"),
		Scheme:   mgr.GetScheme(),
		ZkClient: new(zkClient.DefaultZookeeperClient),
	}).SetupWithManager(mgr); err != nil {
		log.Error(err, "unable to create controller", "controller", "ZookeeperCluster")
		os.Exit(1)
	}
	// +kubebuilder:scaffold:builder

	readiness := &cacheReadiness{}
	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		log.Error(err, "unable to add health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", readiness.Check); err != nil {
		log.Error(err, "unable to add readiness check")
		os.Exit(1)
	}
	// Registration runs after the manager has started its health server. The
	// runnable signals itself ready immediately so slow discovery cannot delay
	// liveness; readiness remains unsuccessful until registration and sync finish.
	if err := mgr.Add(&informerRegistrationRunnable{
		informerCache: mgr.GetCache(),
		readiness:     readiness,
	}); err != nil {
		log.Error(err, "unable to add controller informer registration")
		os.Exit(1)
	}

	ctx := ctrl.SetupSignalHandler()
	log.Info("starting manager")
	if err := mgr.Start(ctx); err != nil {
		log.Error(err, "problem running manager")
		os.Exit(1)
	}
}

// discoveryMapperProvider bounds only discovery HTTP requests. The manager's
// shared watch/reconcile client is not copied or given a response-body timeout.
func discoveryMapperProvider(cfg *rest.Config, httpClient *http.Client) (meta.RESTMapper, error) {
	return apiutil.NewDynamicRESTMapper(cfg, discoveryHTTPClient(httpClient))
}

func discoveryHTTPClient(httpClient *http.Client) *http.Client {
	return &http.Client{
		Transport:     httpClient.Transport,
		CheckRedirect: httpClient.CheckRedirect,
		Jar:           httpClient.Jar,
		Timeout:       60 * time.Second,
	}
}

// controllerCacheObjects are the For/Owns watches registered by
// ZookeeperClusterReconciler.SetupWithManager. A manager runnable registers
// them after the health server starts so request-time readiness never performs
// discovery or creates an informer while holding the cache mutex.
var controllerCacheObjects = []client.Object{
	&api.ZookeeperCluster{},
	&appsv1.StatefulSet{},
	&corev1.Service{},
	&corev1.Pod{},
}

type namedInformer struct {
	kind     string
	informer cache.Informer
}

func registerControllerInformers(ctx context.Context, informerCache cache.Cache, objects ...client.Object) ([]namedInformer, error) {
	registered := make([]namedInformer, 0, len(objects))
	for _, obj := range objects {
		informer, err := informerCache.GetInformer(ctx, obj)
		if err != nil {
			return nil, fmt.Errorf("register informer for %T: %w", obj, err)
		}
		registered = append(registered, namedInformer{
			kind:     fmt.Sprintf("%T", obj),
			informer: informer,
		})
	}
	return registered, nil
}

// informerRegistrationRunnable registers the controller's informers after the
// manager has started serving health probes. It does not need leader election.
type informerRegistrationRunnable struct {
	informerCache cache.Cache
	readiness     *cacheReadiness
}

func (r *informerRegistrationRunnable) NeedLeaderElection() bool {
	return false
}

func (r *informerRegistrationRunnable) Start(ctx context.Context) error {
	registrationCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	informers, err := registerControllerInformers(registrationCtx, r.informerCache, controllerCacheObjects...)
	cancel()
	if err != nil {
		r.readiness.setError(err)
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("register controller informers: %w", err)
	}
	r.readiness.setInformers(informers)
	<-ctx.Done()
	return nil
}

// cacheReadiness is deliberately non-blocking: requests only snapshot the
// registered informer state. They never perform discovery, create informers,
// or acquire the cache mutex. Liveness remains a separate dependency-free ping.
type cacheReadiness struct {
	mu         sync.RWMutex
	informers  []namedInformer
	registered bool
	err        error
}

func (r *cacheReadiness) setInformers(informers []namedInformer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.informers = append([]namedInformer(nil), informers...)
	r.registered = true
	r.err = nil
}

func (r *cacheReadiness) setError(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.err = err
}

func (r *cacheReadiness) Check(_ *http.Request) error {
	r.mu.RLock()
	registered := r.registered
	registrationErr := r.err
	informers := append([]namedInformer(nil), r.informers...)
	r.mu.RUnlock()

	if registrationErr != nil {
		return fmt.Errorf("controller informer registration failed: %w", registrationErr)
	}
	if !registered {
		return errors.New("controller informers have not been registered")
	}
	for _, item := range informers {
		if !item.informer.HasSynced() {
			return fmt.Errorf("cache for %s has not synced", item.kind)
		}
	}
	return nil
}

// getWatchNamespace returns the Namespace the operator should be watching for changes
func getWatchNamespace() (string, error) {
	// WatchNamespaceEnvVar is the constant for env variable WATCH_NAMESPACE
	// which specifies the Namespace to watch.
	// An empty value means the operator is running with cluster scope.
	var watchNamespaceEnvVar = "WATCH_NAMESPACE"

	ns, found := os.LookupEnv(watchNamespaceEnvVar)
	if !found {
		return "", fmt.Errorf("%s must be set", watchNamespaceEnvVar)
	}
	return ns, nil
}

func GetOperatorNamespace() (string, error) {
	nsBytes, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace")
	if err != nil {
		if os.IsNotExist(err) {
			return "", errors.New("file does not exist")
		}
		return "", err
	}
	ns := strings.TrimSpace(string(nsBytes))
	return ns, nil
}
