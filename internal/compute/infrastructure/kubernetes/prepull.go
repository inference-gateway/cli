package kubernetes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sunstructured "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8sschema "k8s.io/apimachinery/pkg/runtime/schema"
	k8sdynamic "k8s.io/client-go/dynamic"

	config "github.com/inference-gateway/cli/config"
	computedomain "github.com/inference-gateway/cli/internal/compute/domain"
)

// The DaemonSet a pre-pull runs, and how it is told apart from a session's
// pods: its own label, never the workspace label the session pods carry.
const (
	labelPrepull            = "inference-gateway.com/prepull"
	prepullNamePrefix       = "infer-prepull-"
	prepullNameHashLength   = 12
	prepullPoll             = 2 * time.Second
	reasonContainerCreating = "ContainerCreating"
)

var (
	daemonSetGVR = k8sschema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "daemonsets"}
	podGVR       = k8sschema.GroupVersionResource{Version: "v1", Resource: "pods"}
)

// Prepull makes every node of the workspace's cluster hold its image: it runs
// the image asleep on each node through a DaemonSet, which stays so a new tag
// is pulled before a session asks for it, and reports each node's pull as it
// changes until every node has pulled or failed. It errs when any node failed.
func Prepull(ctx context.Context, entry config.WorkspaceEntry, report func(computedomain.NodePull)) error {
	clients, err := Connect(entry.Kubeconfig, entry.Context, "workspace "+entry.Name)
	if err != nil {
		return err
	}
	return prepull(ctx, entry, clients.Dynamic, report)
}

func prepull(ctx context.Context, entry config.WorkspaceEntry, dynamic k8sdynamic.Interface, report func(computedomain.NodePull)) error {
	if err := applyPrepull(ctx, entry, dynamic); err != nil {
		return err
	}
	ticker := time.NewTicker(prepullPoll)
	defer ticker.Stop()
	reported := map[string]computedomain.NodePull{}
	for {
		pulls, settled, err := nodePulls(ctx, entry, dynamic)
		if err != nil {
			return err
		}
		for _, pull := range pulls {
			if reported[pull.Node] != pull {
				reported[pull.Node] = pull
				report(pull)
			}
		}
		if settled {
			return failedPulls(pulls)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the image of workspace %s is still pulling: %w", entry.Name, ctx.Err())
		case <-ticker.C:
		}
	}
}

func failedPulls(pulls []computedomain.NodePull) error {
	failed := 0
	for _, pull := range pulls {
		if pull.State == computedomain.PullFailed {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("the image failed to pull on %d of %d nodes", failed, len(pulls))
	}
	return nil
}

func prepullName(workspace string) string {
	sum := sha256.Sum256([]byte(workspace))
	return prepullNamePrefix + hex.EncodeToString(sum[:])[:prepullNameHashLength]
}

// applyPrepull creates the workspace's pre-pull DaemonSet, or rewrites the one
// there so it carries the workspace's current image.
func applyPrepull(ctx context.Context, entry config.WorkspaceEntry, dynamic k8sdynamic.Interface) error {
	daemonSets := dynamic.Resource(daemonSetGVR).Namespace(entry.Namespace)
	_, err := daemonSets.Create(ctx, prepullDaemonSet(entry), metav1.CreateOptions{})
	if k8serrors.IsAlreadyExists(err) {
		_, err = daemonSets.Update(ctx, prepullDaemonSet(entry), metav1.UpdateOptions{})
	}
	if err != nil {
		return fmt.Errorf("creating the pre-pull DaemonSet for workspace %s: %w", entry.Name, err)
	}
	return nil
}

func prepullDaemonSet(entry config.WorkspaceEntry) *k8sunstructured.Unstructured {
	labels := map[string]any{labelPrepull: entry.Name}
	return &k8sunstructured.Unstructured{Object: map[string]any{
		"apiVersion": "apps/v1",
		"kind":       "DaemonSet",
		"metadata":   map[string]any{"name": prepullName(entry.Name), "namespace": entry.Namespace, "labels": labels},
		"spec": map[string]any{
			"selector": map[string]any{"matchLabels": labels},
			"template": map[string]any{
				"metadata": map[string]any{"labels": labels},
				"spec": map[string]any{
					"tolerations": []any{map[string]any{"operator": "Exists"}},
					"containers": []any{map[string]any{
						"name":            "image",
						"image":           entry.Image,
						"imagePullPolicy": "IfNotPresent",
						"command":         []any{"sleep", "infinity"},
					}},
				},
			},
		},
	}}
}

// nodePulls reads how far each node got, and whether every node the DaemonSet
// schedules has a pod that pulled or failed.
func nodePulls(ctx context.Context, entry config.WorkspaceEntry, dynamic k8sdynamic.Interface) ([]computedomain.NodePull, bool, error) {
	daemonSet, err := dynamic.Resource(daemonSetGVR).Namespace(entry.Namespace).Get(ctx, prepullName(entry.Name), metav1.GetOptions{})
	if err != nil {
		return nil, false, fmt.Errorf("reading the pre-pull DaemonSet of workspace %s: %w", entry.Name, err)
	}
	desired, _, _ := k8sunstructured.NestedInt64(daemonSet.Object, "status", "desiredNumberScheduled")
	pods, err := dynamic.Resource(podGVR).Namespace(entry.Namespace).List(ctx, metav1.ListOptions{LabelSelector: labelPrepull + "=" + entry.Name})
	if err != nil {
		return nil, false, fmt.Errorf("listing the pre-pull pods of workspace %s: %w", entry.Name, err)
	}
	pulls := make([]computedomain.NodePull, 0, len(pods.Items))
	settled := desired > 0 && int64(len(pods.Items)) >= desired
	for _, pod := range pods.Items {
		pull := nodePull(pod)
		settled = settled && pull.Settled()
		pulls = append(pulls, pull)
	}
	return pulls, settled, nil
}

// nodePull reads one pod's container state: no state yet is a pod still
// landing on its node, ContainerCreating is the pull, running is pulled, and
// any other waiting or a termination is a failure the kubelet names.
func nodePull(pod k8sunstructured.Unstructured) computedomain.NodePull {
	node, _, _ := k8sunstructured.NestedString(pod.Object, "spec", "nodeName")
	pull := computedomain.NodePull{Node: node, State: computedomain.PullScheduling}
	statuses, _, _ := k8sunstructured.NestedSlice(pod.Object, "status", "containerStatuses")
	if len(statuses) == 0 {
		return pull
	}
	status, _ := statuses[0].(map[string]any)
	if _, running, _ := k8sunstructured.NestedMap(status, "state", "running"); running {
		pull.State = computedomain.PullPulled
		return pull
	}
	state, _, _ := k8sunstructured.NestedMap(status, "state")
	for _, kind := range []string{"waiting", "terminated"} {
		reason, _, _ := k8sunstructured.NestedString(state, kind, "reason")
		message, _, _ := k8sunstructured.NestedString(state, kind, "message")
		if reason == "" && message == "" {
			continue
		}
		if reason == reasonContainerCreating {
			pull.State = computedomain.PullPulling
			return pull
		}
		pull.State, pull.Detail = computedomain.PullFailed, reason
		if message != "" {
			pull.Detail = reason + ": " + message
		}
		return pull
	}
	return pull
}
