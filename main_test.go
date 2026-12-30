/**
 * Copyright (c) 2018 Dell Inc., or its subsidiaries. All Rights Reserved.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	api "github.com/pravega/zookeeper-operator/api/v1beta1"
	apimachineryruntime "k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/cache/informertest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func newReadinessTestCache(t *testing.T) *informertest.FakeInformers {
	t.Helper()
	scheme := apimachineryruntime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatalf("add Kubernetes types to scheme: %v", err)
	}
	if err := api.AddToScheme(scheme); err != nil {
		t.Fatalf("add ZooKeeper types to scheme: %v", err)
	}
	return &informertest.FakeInformers{Scheme: scheme}
}

func TestCacheReadinessCheck(t *testing.T) {
	for _, obj := range controllerCacheObjects {
		t.Run(fmt.Sprintf("%T", obj), func(t *testing.T) {
			fakeCache := newReadinessTestCache(t)
			informer, err := fakeCache.FakeInformerFor(obj)
			if err != nil {
				t.Fatalf("create fake informer: %v", err)
			}
			registered, err := registerControllerInformers(context.Background(), fakeCache, obj)
			if err != nil {
				t.Fatalf("register informer: %v", err)
			}
			readiness := &cacheReadiness{}
			req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
			if err := readiness.Check(req); err == nil {
				t.Fatal("readiness succeeded before informer registration")
			}

			readiness.setInformers(registered)
			informer.Synced = false
			if err := readiness.Check(req); err == nil {
				t.Fatal("readiness succeeded before the required informer synced")
			}

			informer.Synced = true
			// Request-time readiness must not call GetInformer or discovery again.
			fakeCache.Error = errors.New("unexpected request-time discovery")
			if err := readiness.Check(req); err != nil {
				t.Fatalf("readiness failed after the required informer synced: %v", err)
			}
		})
	}
}

func TestCacheReadinessCheckAllInformers(t *testing.T) {
	fakeCache := newReadinessTestCache(t)
	registered, err := registerControllerInformers(context.Background(), fakeCache, controllerCacheObjects...)
	if err != nil {
		t.Fatalf("register informers: %v", err)
	}
	if len(registered) != len(controllerCacheObjects) {
		t.Fatalf("registered %d informers, want %d", len(registered), len(controllerCacheObjects))
	}
	readiness := &cacheReadiness{}
	readiness.setInformers(registered)
	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	if err := readiness.Check(req); err == nil {
		t.Fatal("readiness succeeded while every informer was unsynced")
	}
	for _, obj := range controllerCacheObjects {
		informer, err := fakeCache.FakeInformerFor(obj)
		if err != nil {
			t.Fatalf("get fake informer: %v", err)
		}
		informer.Synced = true
	}
	if err := readiness.Check(req); err != nil {
		t.Fatalf("readiness failed after every informer synced: %v", err)
	}
}

func TestRegisterControllerInformersPropagatesErrors(t *testing.T) {
	fakeCache := newReadinessTestCache(t)
	fakeCache.Error = errors.New("list denied")
	if _, err := registerControllerInformers(context.Background(), fakeCache, controllerCacheObjects[0]); err == nil {
		t.Fatal("registration succeeded despite an informer error")
	}
}

func TestDiscoveryHTTPClientScopesTimeout(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("create cookie jar: %v", err)
	}
	redirectErr := errors.New("redirect rejected")
	original := &http.Client{
		Transport: http.DefaultTransport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return redirectErr
		},
		Jar: jar,
	}

	scoped := discoveryHTTPClient(original)
	if original.Timeout != 0 {
		t.Fatalf("original client timeout changed to %s", original.Timeout)
	}
	if scoped == original {
		t.Fatal("discovery client aliases the manager client")
	}
	if scoped.Timeout != 60*time.Second {
		t.Fatalf("discovery client timeout is %s, want 60s", scoped.Timeout)
	}
	if scoped.Transport != original.Transport {
		t.Fatal("discovery client did not preserve the transport")
	}
	if scoped.Jar != original.Jar {
		t.Fatal("discovery client did not preserve the cookie jar")
	}
	if err := scoped.CheckRedirect(nil, nil); !errors.Is(err, redirectErr) {
		t.Fatalf("discovery client did not preserve redirect policy: %v", err)
	}
}

type blockingInformerCache struct {
	cache.Cache
	started chan struct{}
	release chan struct{}
	err     error
}

func (c *blockingInformerCache) GetInformer(ctx context.Context, _ client.Object) (cache.Informer, error) {
	close(c.started)
	select {
	case <-c.release:
		return nil, c.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestInformerRegistrationDoesNotBlockReadiness(t *testing.T) {
	blockingCache := &blockingInformerCache{
		Cache:   newReadinessTestCache(t),
		started: make(chan struct{}),
		release: make(chan struct{}),
		err:     errors.New("list denied"),
	}
	readiness := &cacheReadiness{}
	runnable := &informerRegistrationRunnable{
		informerCache: blockingCache,
		readiness:     readiness,
	}
	if runnable.NeedLeaderElection() {
		t.Fatal("informer registration must run on every replica, not only the leader")
	}

	startDone := make(chan error, 1)
	go func() {
		startDone <- runnable.Start(context.Background())
	}()
	select {
	case <-blockingCache.started:
	case <-time.After(time.Second):
		t.Fatal("informer registration did not start")
	}

	checkDone := make(chan error, 1)
	go func() {
		checkDone <- readiness.Check(httptest.NewRequest(http.MethodGet, "/readyz", nil))
	}()
	select {
	case err := <-checkDone:
		if err == nil || !strings.Contains(err.Error(), "not been registered") {
			t.Fatalf("readiness during blocked registration returned %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("readiness blocked behind informer registration")
	}

	close(blockingCache.release)
	select {
	case err := <-startDone:
		if err == nil || !strings.Contains(err.Error(), "list denied") {
			t.Fatalf("registration returned %v, want list denied", err)
		}
	case <-time.After(time.Second):
		t.Fatal("registration did not return after being released")
	}
	if err := readiness.Check(httptest.NewRequest(http.MethodGet, "/readyz", nil)); err == nil || !strings.Contains(err.Error(), "registration failed") {
		t.Fatalf("readiness did not report registration failure: %v", err)
	}
}
