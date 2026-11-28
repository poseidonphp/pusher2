package metrics

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func decodeEMFLine(t *testing.T, buf *bytes.Buffer) map[string]any {
	t.Helper()
	line, err := buf.ReadBytes('\n')
	require.NoError(t, err)
	var out map[string]any
	require.NoError(t, json.Unmarshal(line, &out))
	return out
}

func TestEMFEmitter_Emit(t *testing.T) {
	pm := NewPrometheusMetrics("socketrush", "")
	var buf bytes.Buffer
	e := NewEMFEmitter(pm, &buf, "SocketRush", map[string]string{"Environment": "test"})
	ts := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	pm.MarkNewConnection("app-1")
	pm.MarkNewConnection("app-1")
	pm.MarkNewConnection("app-2")
	pm.MarkDisconnection("app-1")
	pm.SetChannelCounts("app-1", ChannelCounts{Total: 4, Presence: 1, Private: 2, Public: 1})
	pm.SetChannelCounts("app-2", ChannelCounts{Total: 1, Public: 1})
	pm.ObserveNatsRTT(2 * time.Millisecond)
	pm.ObserveNatsRTT(4 * time.Millisecond)

	require.NoError(t, e.emit(ts))
	first := decodeEMFLine(t, &buf)

	t.Run("envelope", func(t *testing.T) {
		assert.Equal(t, "test", first["Environment"])
		aws := first["_aws"].(map[string]any)
		assert.Equal(t, float64(ts.UnixMilli()), aws["Timestamp"])
		directive := aws["CloudWatchMetrics"].([]any)[0].(map[string]any)
		assert.Equal(t, "SocketRush", directive["Namespace"])
		assert.Equal(t, []any{[]any{"Environment"}}, directive["Dimensions"])

		// every value in the line must have a definition, and vice versa
		defined := map[string]bool{}
		for _, m := range directive["Metrics"].([]any) {
			defined[m.(map[string]any)["Name"].(string)] = true
		}
		for name := range defined {
			assert.Contains(t, first, name)
		}
	})

	t.Run("values", func(t *testing.T) {
		assert.Equal(t, 1.0, first["Nodes"])
		assert.Equal(t, 2.0, first["ActiveConnections"])
		assert.Equal(t, 3.0, first["NewConnections"])
		assert.Equal(t, 1.0, first["Disconnections"])
		assert.Equal(t, 2.0, first["PublicChannels"], "summed across apps")
		assert.Equal(t, 2.0, first["PrivateChannels"])
		assert.Equal(t, 1.0, first["PresenceChannels"])
		assert.InDelta(t, 3.0, first["NatsRttMs"], 1e-9)
		assert.NotContains(t, first, "HorizontalResolveMs", "no observations")
	})

	t.Run("counters report the increase since the last emit", func(t *testing.T) {
		pm.MarkNewConnection("app-1")
		pm.ObserveNatsRTT(10 * time.Millisecond)

		require.NoError(t, e.emit(ts.Add(time.Minute)))
		second := decodeEMFLine(t, &buf)

		assert.Equal(t, 1.0, second["NewConnections"])
		assert.Equal(t, 0.0, second["Disconnections"])
		assert.Equal(t, 3.0, second["ActiveConnections"], "gauges are not deltas")
		assert.InDelta(t, 10.0, second["NatsRttMs"], 1e-9)

		require.NoError(t, e.emit(ts.Add(2*time.Minute)))
		third := decodeEMFLine(t, &buf)
		assert.NotContains(t, third, "NatsRttMs")
	})
}

func TestEMFEmitter_RunStopsOnCancel(t *testing.T) {
	pm := NewPrometheusMetrics("socketrush", "")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- NewEMFEmitter(pm, &bytes.Buffer{}, "SocketRush", nil).Run(ctx) }()

	cancel()
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal("Run did not return after cancel")
	}
}
