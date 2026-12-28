package auth

import (
	"context"
	"errors"
	"time"

	"github.com/shibukawa/popcornweb/authstate"
	"github.com/shibukawa/popcornweb/pwruntime"
)

// approvalState is pwruntime.ApprovalStore over the backend's state store.
type approvalState struct {
	raw    authstate.RawStore
	reader authstate.RawReader
}

// openApprovals opens the Operations extension's store. Reading an operation
// without consuming it needs a backend that can read, which every built-in
// backend can.
func openApprovals(ctx context.Context, rt *runtime) (pwruntime.ApprovalStore, error) {
	if rt.backend.OpenState == nil {
		return nil, nil
	}
	raw, err := rt.backend.OpenState(ctx, "poppyops")
	if err != nil {
		return nil, err
	}
	if pruner, sweeps := raw.(statePruner); sweeps {
		rt.pruners = append(rt.pruners, pruner)
	}
	reader, ok := raw.(authstate.RawReader)
	if !ok {
		return nil, errors.New("auth: the backend cannot read state without consuming it, which Personal Agent Protocol approvals need")
	}
	return approvalState{raw: raw, reader: reader}, nil
}

func (s approvalState) Put(ctx context.Context, key string, value []byte, expiresAt time.Time) error {
	return s.raw.Put(ctx, key, value, expiresAt)
}

func (s approvalState) Get(ctx context.Context, key string) ([]byte, error) {
	return s.reader.Get(ctx, key)
}

func (s approvalState) Take(ctx context.Context, key string) ([]byte, error) {
	return s.raw.Take(ctx, key)
}
