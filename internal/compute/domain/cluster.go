package domain

// ClusterStatus is what a check of one cluster found: whether it is reachable
// and runs the operator, its Kubernetes version, and how many sessions run on
// it across every workspace that names it.
type ClusterStatus struct {
	Name              string
	Namespace         string
	Reachable         bool
	Error             string
	KubernetesVersion string
	Sessions          int
}

// The states a node's pull of a workspace image passes through: waiting for
// the pod to land on the node, pulling, pulled, or failed with the kubelet's
// reason.
const (
	PullScheduling = "scheduling"
	PullPulling    = "pulling"
	PullPulled     = "pulled"
	PullFailed     = "failed"
)

// NodePull is how far one node got pulling a workspace's image.
type NodePull struct {
	Node   string
	State  string
	Detail string
}

// Settled reports whether the pull on this node is over, pulled or failed.
func (p NodePull) Settled() bool {
	return p.State == PullPulled || p.State == PullFailed
}
