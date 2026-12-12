package kubernetes

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/informers"
	k8s "k8s.io/client-go/kubernetes"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/tools/cache"
)

// informerSyncTimeout bounds the initial pod list of a namespace informer.
const informerSyncTimeout = 45 * time.Second

// nsInformer is a pod informer for one namespace, shared by every tail in that namespace.
type nsInformer struct {
	factory  informers.SharedInformerFactory
	informer cache.SharedIndexInformer
	lister   corelisters.PodLister
	stopCh   chan struct{}
	refs     int // guarded by cluster.mu
}

func (n *nsInformer) stop() {
	close(n.stopCh)
	n.factory.Shutdown()
}

// slimPod drops fields Avalok never reads so a namespace with thousands of pods stays cheap.
func slimPod(obj any) (any, error) {
	if p, ok := obj.(*corev1.Pod); ok {
		p.ManagedFields = nil
		delete(p.Annotations, corev1.LastAppliedConfigAnnotation)
		p.Spec.Volumes = nil
		for i := range p.Spec.Containers {
			p.Spec.Containers[i].Env = nil
			p.Spec.Containers[i].VolumeMounts = nil
		}
		for i := range p.Spec.InitContainers {
			p.Spec.InitContainers[i].Env = nil
			p.Spec.InitContainers[i].VolumeMounts = nil
		}
	}
	return obj, nil
}

// podInformer returns the started and synced pod informer for ns. Call the returned release
// when done; the informer stops when its last user releases it.
func (c *cluster) podInformer(ctx context.Context, cs k8s.Interface, ns string) (*nsInformer, func(), error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, nil, fmt.Errorf("connection closed")
	}
	inf := c.informers[ns]
	if inf == nil {
		f := informers.NewSharedInformerFactoryWithOptions(cs, 0,
			informers.WithNamespace(ns), informers.WithTransform(slimPod))
		pods := f.Core().V1().Pods()
		inf = &nsInformer{factory: f, informer: pods.Informer(), lister: pods.Lister(), stopCh: make(chan struct{})}
		c.informers[ns] = inf
		f.Start(inf.stopCh)
	}
	inf.refs++
	c.mu.Unlock()

	var once bool
	rel := func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if once {
			return
		}
		once = true
		inf.refs--
		if inf.refs == 0 && c.informers[ns] == inf {
			delete(c.informers, ns)
			inf.stop()
		}
	}

	if !inf.informer.HasSynced() {
		waitCtx, cancel := context.WithTimeout(ctx, informerSyncTimeout)
		defer cancel()
		if !cache.WaitForCacheSync(waitCtx.Done(), inf.informer.HasSynced) {
			rel()
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			return nil, nil, fmt.Errorf("could not list and watch pods in namespace %s within %s (check that Avalok may list/watch pods there)", ns, informerSyncTimeout)
		}
	}
	return inf, rel, nil
}
