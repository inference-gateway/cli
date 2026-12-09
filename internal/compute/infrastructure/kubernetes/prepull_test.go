package kubernetes

import (
	"context"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sunstructured "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	k8sschema "k8s.io/apimachinery/pkg/runtime/schema"
	k8sdynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"

	config "github.com/inference-gateway/cli/config"
	computedomain "github.com/inference-gateway/cli/internal/compute/domain"
)

var prepullEntry = config.WorkspaceEntry{Name: "builder", Namespace: "agents", Image: "ghcr.io/inference-gateway/computer:1.0"}

// fakePrepullCluster answers the DaemonSet's status with the number of nodes
// and holds one pre-pull pod per state given, on nodes node-0, node-1, ...
func fakePrepullCluster(t *testing.T, nodes int, states ...map[string]any) *k8sdynamicfake.FakeDynamicClient {
	t.Helper()
	dynamic := k8sdynamicfake.NewSimpleDynamicClientWithCustomListKinds(k8sruntime.NewScheme(), map[k8sschema.GroupVersionResource]string{podGVR: "PodList", daemonSetGVR: "DaemonSetList"})
	dynamic.PrependReactor("get", "daemonsets", func(k8stesting.Action) (bool, k8sruntime.Object, error) {
		daemonSet := prepullDaemonSet(prepullEntry)
		daemonSet.Object["status"] = map[string]any{"desiredNumberScheduled": int64(nodes)}
		return true, daemonSet, nil
	})
	for i, state := range states {
		pod := &k8sunstructured.Unstructured{Object: map[string]any{
			"apiVersion": "v1",
			"kind":       "Pod",
			"metadata":   map[string]any{"name": "prepull-" + string(rune('a'+i)), "namespace": "agents", "labels": map[string]any{labelPrepull: "builder"}},
			"spec":       map[string]any{"nodeName": "node-" + string(rune('0'+i))},
			"status":     map[string]any{"containerStatuses": []any{map[string]any{"name": "image", "state": state}}},
		}}
		if _, err := dynamic.Resource(podGVR).Namespace("agents").Create(t.Context(), pod, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	return dynamic
}

func collectPulls(pulls *[]computedomain.NodePull) func(computedomain.NodePull) {
	return func(pull computedomain.NodePull) { *pulls = append(*pulls, pull) }
}

func TestPrepullReportsEveryNodeAndFailsOnAFailedPull(t *testing.T) {
	running := map[string]any{"running": map[string]any{}}
	backoff := map[string]any{"waiting": map[string]any{"reason": "ImagePullBackOff", "message": "Back-off pulling image"}}
	dynamic := fakePrepullCluster(t, 2, running, backoff)
	var pulls []computedomain.NodePull

	err := prepull(t.Context(), prepullEntry, dynamic, collectPulls(&pulls))

	if err == nil || !strings.Contains(err.Error(), "failed to pull on 1 of 2 nodes") {
		t.Fatalf("prepull = %v, want the failed node counted", err)
	}
	want := []computedomain.NodePull{
		{Node: "node-0", State: computedomain.PullPulled},
		{Node: "node-1", State: computedomain.PullFailed, Detail: "ImagePullBackOff: Back-off pulling image"},
	}
	if len(pulls) != len(want) || pulls[0] != want[0] || pulls[1] != want[1] {
		t.Fatalf("reported %+v, want %+v", pulls, want)
	}
}

func TestPrepullKeepsWaitingWhileANodePulls(t *testing.T) {
	pulling := map[string]any{"waiting": map[string]any{"reason": reasonContainerCreating}}
	dynamic := fakePrepullCluster(t, 1, pulling)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	var pulls []computedomain.NodePull

	err := prepull(ctx, prepullEntry, dynamic, collectPulls(&pulls))

	if err == nil || !strings.Contains(err.Error(), "still pulling") {
		t.Fatalf("prepull = %v, want to run out of time while pulling", err)
	}
	if len(pulls) != 1 || pulls[0].State != computedomain.PullPulling {
		t.Fatalf("reported %+v, want one node pulling", pulls)
	}
}

func TestPrepullRewritesTheDaemonSetItFinds(t *testing.T) {
	dynamic := fakePrepullCluster(t, 1, map[string]any{"running": map[string]any{}})
	if _, err := dynamic.Resource(daemonSetGVR).Namespace("agents").Create(t.Context(), prepullDaemonSet(config.WorkspaceEntry{Name: "builder", Namespace: "agents", Image: "old"}), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	dynamic.ClearActions()

	if err := prepull(t.Context(), prepullEntry, dynamic, func(computedomain.NodePull) {}); err != nil {
		t.Fatalf("prepull = %v", err)
	}

	var updated *k8sunstructured.Unstructured
	for _, action := range dynamic.Actions() {
		if update, ok := action.(k8stesting.UpdateAction); ok && action.GetResource() == daemonSetGVR {
			updated, _ = update.GetObject().(*k8sunstructured.Unstructured)
		}
	}
	if updated == nil {
		t.Fatal("the existing DaemonSet was not updated")
	}
	containers, _, _ := k8sunstructured.NestedSlice(updated.Object, "spec", "template", "spec", "containers")
	if container, _ := containers[0].(map[string]any); container["image"] != prepullEntry.Image {
		t.Fatalf("updated image = %v, want %s", container["image"], prepullEntry.Image)
	}
}
