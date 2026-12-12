package hub

import (
	"context"

	"github.com/avalokhq/avalok/internal/connector/agentconn"
)

// Fabric is the api and worker tiers' view of the hub layer: watch streams, stop upstreams of
// changed sources, disconnect revoked agents, and call agents.
type Fabric interface {
	Streams
	StopSource(ctx context.Context, sourceID, reason string)
	DisconnectAgent(ctx context.Context, agentID string)
	AgentTransport() agentconn.Transport
}

// Local returns a Fabric served entirely by this in-process hub (role=all, single replica).
func (h *Hub) Local() Fabric { return localFabric{h} }

type localFabric struct{ h *Hub }

func (l localFabric) Attach(ctx context.Context, req AttachRequest, fn func(Event)) (*AttachResult, func(), error) {
	return l.h.Attach(ctx, req, fn)
}

func (l localFabric) StopSource(_ context.Context, sourceID, reason string) {
	l.h.StopSource(sourceID, reason)
}

func (l localFabric) DisconnectAgent(_ context.Context, agentID string) {
	l.h.Gateway.Disconnect(agentID, "revoked")
}

func (l localFabric) AgentTransport() agentconn.Transport { return l.h.Transport() }

// AgentTransport implements Fabric: the Remote proxies agent calls to the owning hub.
func (rm *Remote) AgentTransport() agentconn.Transport { return rm }
