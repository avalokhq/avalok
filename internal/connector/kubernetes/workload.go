package kubernetes

import (
	"errors"
	"context"
	"fmt"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	k8s "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/pager"

	"github.com/avalokhq/avalok/internal/model"
)

func status(h model.Health, msg string) model.Status {
	now := time.Now().UTC()
	return model.Status{Health: h, Message: msg, CheckedAt: &now}
}

// podMatcher decides which pods of a namespace belong to a source.
type podMatcher struct {
	selector labels.Selector
	podName  string // KindPod
	cronJob  string // KindCronJob: pods of jobs named <cronjob>-<n>
}

func (m podMatcher) matches(p *corev1.Pod) bool {
	if m.podName != "" {
		return p.Name == m.podName
	}
	if !m.selector.Matches(labels.Set(p.Labels)) {
		return false
	}
	if m.cronJob != "" {
		return ownedByCronJob(p, m.cronJob)
	}
	return true
}

// ownedByCronJob reports whether the pod's Job looks like one started by the CronJob. Job names
// are <cronjob>-<scheduled minute>, which avoids watching Jobs just for the owner chain.
func ownedByCronJob(p *corev1.Pod, cronJob string) bool {
	for _, o := range p.OwnerReferences {
		if o.Kind != "Job" || !strings.HasPrefix(o.Name, cronJob+"-") {
			continue
		}
		suffix := o.Name[len(cronJob)+1:]
		if suffix != "" && strings.Trim(suffix, "0123456789") == "" {
			return true
		}
	}
	return false
}

// resolveMatcher builds the pod matcher from the workload spec (or the configured selector).
func resolveMatcher(ctx context.Context, cs k8s.Interface, w workloadRef) (podMatcher, error) {
	if w.Name == "" {
		sel, err := labels.Parse(w.Selector)
		if err != nil {
			return podMatcher{}, fmt.Errorf("invalid selector: %w", err)
		}
		return podMatcher{selector: sel}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	get := metav1.GetOptions{}
	var ls *metav1.LabelSelector
	switch w.Kind {
	case KindDeployment:
		o, err := cs.AppsV1().Deployments(w.Namespace).Get(ctx, w.Name, get)
		if err != nil {
			return podMatcher{}, workloadErr(w, err)
		}
		ls = o.Spec.Selector
	case KindStatefulSet:
		o, err := cs.AppsV1().StatefulSets(w.Namespace).Get(ctx, w.Name, get)
		if err != nil {
			return podMatcher{}, workloadErr(w, err)
		}
		ls = o.Spec.Selector
	case KindDaemonSet:
		o, err := cs.AppsV1().DaemonSets(w.Namespace).Get(ctx, w.Name, get)
		if err != nil {
			return podMatcher{}, workloadErr(w, err)
		}
		ls = o.Spec.Selector
	case KindJob:
		o, err := cs.BatchV1().Jobs(w.Namespace).Get(ctx, w.Name, get)
		if err != nil {
			return podMatcher{}, workloadErr(w, err)
		}
		ls = o.Spec.Selector
	case KindCronJob:
		o, err := cs.BatchV1().CronJobs(w.Namespace).Get(ctx, w.Name, get)
		if err != nil {
			return podMatcher{}, workloadErr(w, err)
		}
		return podMatcher{selector: labels.SelectorFromSet(o.Spec.JobTemplate.Spec.Template.Labels), cronJob: o.Name}, nil
	case KindPod:
		return podMatcher{podName: w.Name, selector: labels.Everything()}, nil
	default:
		return podMatcher{}, fmt.Errorf("unknown workload kind %q", w.Kind)
	}
	if ls == nil {
		return podMatcher{}, fmt.Errorf("%s has no pod selector", w)
	}
	sel, err := metav1.LabelSelectorAsSelector(ls)
	if err != nil {
		return podMatcher{}, fmt.Errorf("%s selector: %w", w, err)
	}
	if sel.Empty() {
		// An empty selector would match every pod in the namespace; never do that implicitly.
		return podMatcher{}, fmt.Errorf("%s has an empty pod selector", w)
	}
	return podMatcher{selector: sel}, nil
}

func workloadErr(w workloadRef, err error) error {
	if apierrors.IsNotFound(err) {
		return fmt.Errorf("%s not found", w)
	}
	return fmt.Errorf("getting %s: %w", w, err)
}

// workload is a uniform view of a Kubernetes workload for explore, discovery and checks.
type workload struct {
	Kind        string
	Namespace   string
	Name        string
	Labels      map[string]string
	Annotations map[string]string // pod template annotations overlaid with the workload's own
	Status      model.Status
}

func newWorkload(kind string, meta metav1.ObjectMeta, tmpl *corev1.PodTemplateSpec, st model.Status) workload {
	ann := map[string]string{}
	if tmpl != nil {
		for k, v := range tmpl.Annotations {
			ann[k] = v
		}
	}
	for k, v := range meta.Annotations {
		ann[k] = v
	}
	return workload{Kind: kind, Namespace: meta.Namespace, Name: meta.Name, Labels: meta.Labels, Annotations: ann, Status: st}
}

func replicaStatus(ready, desired int32) model.Status {
	switch {
	case desired == 0:
		return status(model.HealthDown, "scaled to 0 replicas")
	case ready >= desired:
		return status(model.HealthOK, fmt.Sprintf("%d/%d ready", ready, desired))
	case ready > 0:
		return status(model.HealthDegraded, fmt.Sprintf("%d/%d ready", ready, desired))
	}
	return status(model.HealthDown, fmt.Sprintf("0/%d ready", desired))
}

func replicas(p *int32) int32 {
	if p == nil {
		return 1
	}
	return *p
}

func deploymentStatus(o *appsv1.Deployment) model.Status {
	return replicaStatus(o.Status.ReadyReplicas, replicas(o.Spec.Replicas))
}

func statefulSetStatus(o *appsv1.StatefulSet) model.Status {
	return replicaStatus(o.Status.ReadyReplicas, replicas(o.Spec.Replicas))
}

func daemonSetStatus(o *appsv1.DaemonSet) model.Status {
	if o.Status.DesiredNumberScheduled == 0 {
		return status(model.HealthDegraded, "not scheduled on any node")
	}
	return replicaStatus(o.Status.NumberReady, o.Status.DesiredNumberScheduled)
}

func jobStatus(o *batchv1.Job) model.Status {
	for _, c := range o.Status.Conditions {
		if c.Status != corev1.ConditionTrue {
			continue
		}
		switch c.Type {
		case batchv1.JobComplete:
			return status(model.HealthOK, "completed")
		case batchv1.JobFailed:
			return status(model.HealthDown, "failed: "+c.Reason)
		case batchv1.JobSuspended:
			return status(model.HealthDegraded, "suspended")
		}
	}
	if o.Status.Active > 0 {
		ready := int32(0)
		if o.Status.Ready != nil {
			ready = *o.Status.Ready
		}
		return status(model.HealthOK, fmt.Sprintf("running, %d/%d pods ready", ready, o.Status.Active))
	}
	return status(model.HealthDegraded, "no active pods")
}

func cronJobStatus(o *batchv1.CronJob) model.Status {
	if o.Spec.Suspend != nil && *o.Spec.Suspend {
		return status(model.HealthDegraded, "suspended")
	}
	msg := "schedule " + o.Spec.Schedule
	if o.Status.LastScheduleTime != nil {
		msg += ", last run " + o.Status.LastScheduleTime.UTC().Format(time.RFC3339)
	}
	if len(o.Status.Active) > 0 {
		msg += fmt.Sprintf(", %d running", len(o.Status.Active))
	}
	return status(model.HealthOK, msg)
}

func podStatus(p *corev1.Pod) model.Status {
	switch p.Status.Phase {
	case corev1.PodSucceeded:
		return status(model.HealthOK, "completed")
	case corev1.PodFailed:
		return status(model.HealthDown, "failed")
	case corev1.PodPending:
		return status(model.HealthDown, "pending")
	case corev1.PodRunning:
		ready, total := 0, len(p.Status.ContainerStatuses)
		for _, s := range p.Status.ContainerStatuses {
			if s.Ready {
				ready++
			}
		}
		if ready == total {
			return status(model.HealthOK, fmt.Sprintf("running, %d/%d containers ready", ready, total))
		}
		return status(model.HealthDegraded, fmt.Sprintf("running, %d/%d containers ready", ready, total))
	}
	return status(model.HealthUnknown, string(p.Status.Phase))
}

// objectGone is true only when the API server says this named object doesn't exist. A 404 for
// a resource type the cluster doesn't serve, an outage or a permission error is not "gone".
func objectGone(err error, name string) bool {
	if !apierrors.IsNotFound(err) {
		return false
	}
	var se apierrors.APIStatus
	if !errors.As(err, &se) {
		return false
	}
	d := se.Status().Details
	return d != nil && d.Name == name
}

// checkWorkload reports ready vs desired replicas of a workload.
func checkWorkload(ctx context.Context, cs k8s.Interface, w workloadRef) model.Status {
	get := metav1.GetOptions{}
	notFound := func(err error) model.Status {
		if objectGone(err, w.Name) {
			st := status(model.HealthDown, w.String()+" not found")
			st.Gone = true
			return st
		}
		return status(model.HealthDown, err.Error())
	}
	if w.Name == "" {
		pods, err := cs.CoreV1().Pods(w.Namespace).List(ctx, metav1.ListOptions{LabelSelector: w.Selector, Limit: 500})
		if err != nil {
			return status(model.HealthDown, err.Error())
		}
		ready := int32(0)
		for i := range pods.Items {
			if podReady(&pods.Items[i]) {
				ready++
			}
		}
		if len(pods.Items) == 0 {
			// Scaled to zero is not gone; a deleted namespace is.
			if _, err := cs.CoreV1().Namespaces().Get(ctx, w.Namespace, get); w.Namespace != "" && objectGone(err, w.Namespace) {
				st := status(model.HealthDown, "namespace "+w.Namespace+" not found")
				st.Gone = true
				return st
			}
			return status(model.HealthDown, "no pods match the selector")
		}
		return replicaStatus(ready, int32(len(pods.Items)))
	}
	switch w.Kind {
	case KindDeployment:
		o, err := cs.AppsV1().Deployments(w.Namespace).Get(ctx, w.Name, get)
		if err != nil {
			return notFound(err)
		}
		return deploymentStatus(o)
	case KindStatefulSet:
		o, err := cs.AppsV1().StatefulSets(w.Namespace).Get(ctx, w.Name, get)
		if err != nil {
			return notFound(err)
		}
		return statefulSetStatus(o)
	case KindDaemonSet:
		o, err := cs.AppsV1().DaemonSets(w.Namespace).Get(ctx, w.Name, get)
		if err != nil {
			return notFound(err)
		}
		return daemonSetStatus(o)
	case KindJob:
		o, err := cs.BatchV1().Jobs(w.Namespace).Get(ctx, w.Name, get)
		if err != nil {
			return notFound(err)
		}
		return jobStatus(o)
	case KindCronJob:
		o, err := cs.BatchV1().CronJobs(w.Namespace).Get(ctx, w.Name, get)
		if err != nil {
			return notFound(err)
		}
		return cronJobStatus(o)
	case KindPod:
		o, err := cs.CoreV1().Pods(w.Namespace).Get(ctx, w.Name, get)
		if err != nil {
			return notFound(err)
		}
		return podStatus(o)
	}
	return status(model.HealthUnknown, "unknown workload kind "+w.Kind)
}

func podReady(p *corev1.Pod) bool {
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

// listWorkloads lists the workloads of ns ("" = all namespaces): deployments, statefulsets,
// daemonsets, cronjobs, jobs not owned by a cronjob and bare pods. Kinds the credentials may
// not list are skipped; an error is returned only when nothing could be listed.
func listWorkloads(ctx context.Context, cs k8s.Interface, ns string) ([]workload, error) {
	var (
		out      []workload
		firstErr error
		okCount  int
	)
	each := func(list pager.ListPageFunc, fn func(obj runtime.Object)) {
		p := pager.New(list)
		p.PageSize = 500
		err := p.EachListItem(ctx, metav1.ListOptions{}, func(obj runtime.Object) error {
			fn(obj)
			return nil
		})
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			return
		}
		okCount++
	}
	each(func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
		return cs.AppsV1().Deployments(ns).List(ctx, o)
	}, func(obj runtime.Object) {
		d := obj.(*appsv1.Deployment)
		out = append(out, newWorkload(KindDeployment, d.ObjectMeta, &d.Spec.Template, deploymentStatus(d)))
	})
	each(func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
		return cs.AppsV1().StatefulSets(ns).List(ctx, o)
	}, func(obj runtime.Object) {
		s := obj.(*appsv1.StatefulSet)
		out = append(out, newWorkload(KindStatefulSet, s.ObjectMeta, &s.Spec.Template, statefulSetStatus(s)))
	})
	each(func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
		return cs.AppsV1().DaemonSets(ns).List(ctx, o)
	}, func(obj runtime.Object) {
		d := obj.(*appsv1.DaemonSet)
		out = append(out, newWorkload(KindDaemonSet, d.ObjectMeta, &d.Spec.Template, daemonSetStatus(d)))
	})
	each(func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
		return cs.BatchV1().CronJobs(ns).List(ctx, o)
	}, func(obj runtime.Object) {
		c := obj.(*batchv1.CronJob)
		out = append(out, newWorkload(KindCronJob, c.ObjectMeta, &c.Spec.JobTemplate.Spec.Template, cronJobStatus(c)))
	})
	each(func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
		return cs.BatchV1().Jobs(ns).List(ctx, o)
	}, func(obj runtime.Object) {
		j := obj.(*batchv1.Job)
		if hasOwner(j.OwnerReferences, "CronJob") {
			return
		}
		out = append(out, newWorkload(KindJob, j.ObjectMeta, &j.Spec.Template, jobStatus(j)))
	})
	each(func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
		return cs.CoreV1().Pods(ns).List(ctx, o)
	}, func(obj runtime.Object) {
		p := obj.(*corev1.Pod)
		if len(p.OwnerReferences) > 0 {
			return
		}
		out = append(out, newWorkload(KindPod, p.ObjectMeta, nil, podStatus(p)))
	})
	if okCount == 0 && firstErr != nil {
		return nil, firstErr
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return out, nil
}

func hasOwner(refs []metav1.OwnerReference, kind string) bool {
	for _, r := range refs {
		if r.Kind == kind {
			return true
		}
	}
	return false
}

// recommendedLabels returns the workload's app.kubernetes.io/* labels.
func recommendedLabels(l map[string]string) model.Labels {
	out := model.Labels{}
	for k, v := range l {
		if strings.HasPrefix(k, "app.kubernetes.io/") {
			out[k] = v
		}
	}
	return out
}

// sourceLabels are the labels put on a source created from a workload.
func sourceLabels(w workload, cluster string) model.Labels {
	out := model.Labels{model.LabelNamespace: w.Namespace}
	if cluster != "" {
		out[model.LabelCluster] = cluster
	}
	for _, k := range []string{"app.kubernetes.io/part-of", "app.kubernetes.io/component", "app.kubernetes.io/instance"} {
		if v := w.Labels[k]; v != "" {
			out[k] = v
		}
	}
	return out
}

// suggestedSource is the k8s-workload source for a workload.
func suggestedSource(w workload, connID, cluster string) *model.Source {
	return &model.Source{
		Name:         w.Name,
		Kind:         model.SourceK8sWorkload,
		ConnectionID: connID,
		Config: map[string]any{
			"namespace":     w.Namespace,
			"workload_kind": w.Kind,
			"workload_name": w.Name,
		},
		Labels: sourceLabels(w, cluster),
	}
}
