package hooks

import (
	"context"
	"reflect"
	"testing"
)

type mockDispatcher struct {
	calls []string
}

func (m *mockDispatcher) InvokeHook(_ context.Context, hookName, callbackID string, value any, _ []any) (any, error) {
	m.calls = append(m.calls, hookName+":"+callbackID)
	if s, ok := value.(string); ok {
		return s + "[slicevm]", nil
	}
	return value, nil
}

func TestHookPriorityOrderAndReentrancy(t *testing.T) {
	ctx := context.Background()
	reg := New()
	reg.EnableTrace(true)
	md := &mockDispatcher{}
	reg.SetDispatcher(md)

	var order []string
	reg.AddFilter("the_content", "p20", 20, func(_ context.Context, v any, _ ...any) (any, error) {
		order = append(order, "p20")
		return v.(string) + "[20]", nil
	})
	reg.AddFilter("the_content", "p10_a", 10, func(ctx context.Context, v any, _ ...any) (any, error) {
		order = append(order, "p10_a")
		if !reg.DoingFilter("the_content") {
			t.Errorf("expected DoingFilter(the_content)=true")
		}
		return v.(string) + "[10a]", nil
	})
	reg.AddExternalFilter("the_content", "slicevm:cf7", "cb_cf7_shortcode", 11, 1)
	reg.AddFilter("the_content", "p10_b", 10, func(_ context.Context, v any, _ ...any) (any, error) {
		order = append(order, "p10_b")
		return v.(string) + "[10b]", nil
	})

	out, err := reg.ApplyFilters(ctx, "the_content", "hello")
	if err != nil {
		t.Fatalf("apply filters: %v", err)
	}
	if out != "hello[10a][10b][slicevm][20]" {
		t.Fatalf("unexpected filtered output: %v", out)
	}
	if !reflect.DeepEqual(order, []string{"p10_a", "p10_b", "p20"}) {
		t.Fatalf("unexpected priority execution order: %v", order)
	}

	// Verify Clone isolates request-scoped hooks
	req := reg.Clone()
	req.AddAction("init", "req_only", 10, func(_ context.Context, _ ...any) error { return nil })
	if reg.HasFilter("init") {
		t.Fatalf("request-scoped hook leaked into parent registry")
	}
	if err := req.DoAction(ctx, "init"); err != nil {
		t.Fatalf("do action: %v", err)
	}
	if req.DidAction("init") != 1 || reg.DidAction("init") != 0 {
		t.Fatalf("did_action isolation broken")
	}
}
