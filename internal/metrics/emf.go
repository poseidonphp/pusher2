package metrics

import (
	"context"
	"encoding/json"
	"io"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

// EMF (CloudWatch Embedded Metric Format) lets CloudWatch Logs turn a JSON log
// line into CloudWatch metrics. On ECS with the awslogs driver, writing these
// lines to stdout is all that is needed: no agent or sidecar.
// https://docs.aws.amazon.com/AmazonCloudWatch/latest/monitoring/CloudWatch_Embedded_Metric_Format_Specification.html

type emfKind int

const (
	// emfGauge reports the current value, summed across all label values (e.g. all apps).
	emfGauge emfKind = iota
	// emfCounter reports the increase since the previous emit.
	emfCounter
	// emfMeanMillis reports the mean of a seconds histogram's observations since
	// the previous emit, in milliseconds. Skipped when there were no observations.
	emfMeanMillis
)

type emfMetric struct {
	family string // Prometheus metric name, without namespace/subsystem
	name   string // CloudWatch metric name
	kind   emfKind
	unit   string
}

// emfMetrics is the fixed set sent to CloudWatch. Each entry is billed as a
// custom metric per dimension combination, so keep this list short; the full
// set stays available on the Prometheus endpoint.
var emfMetrics = []emfMetric{
	{"active_connections", "ActiveConnections", emfGauge, "Count"},
	{"connections_total", "NewConnections", emfCounter, "Count"},
	{"disconnections_total", "Disconnections", emfCounter, "Count"},
	{"public_channels_total", "PublicChannels", emfGauge, "Count"},
	{"private_channels_total", "PrivateChannels", emfGauge, "Count"},
	{"presence_channels_total", "PresenceChannels", emfGauge, "Count"},
	{"ws_messages_sent_total", "WsMessagesSent", emfCounter, "Count"},
	{"ws_messages_received_total", "WsMessagesReceived", emfCounter, "Count"},
	{"api_messages_total", "ApiMessages", emfCounter, "Count"},
	{"errors_total", "Errors", emfCounter, "Count"},
	{"nats_rtt_seconds", "NatsRttMs", emfMeanMillis, "Milliseconds"},
	{"horizontal_adapter_resolve_duration_seconds", "HorizontalResolveMs", emfMeanMillis, "Milliseconds"},
}

// EMFEmitter periodically writes a snapshot of selected Prometheus metrics as
// one EMF JSON line.
type EMFEmitter struct {
	pm         *PrometheusMetrics
	out        io.Writer
	namespace  string
	dimensions map[string]string

	// previous cumulative values, keyed by Prometheus family name
	prevCount map[string]float64
	prevSum   map[string]float64
}

// NewEMFEmitter creates an emitter that writes to out under the given
// CloudWatch namespace. Every metric carries the given dimensions.
func NewEMFEmitter(pm *PrometheusMetrics, out io.Writer, namespace string, dimensions map[string]string) *EMFEmitter {
	return &EMFEmitter{
		pm:         pm,
		out:        out,
		namespace:  namespace,
		dimensions: dimensions,
		prevCount:  make(map[string]float64),
		prevSum:    make(map[string]float64),
	}
}

// Run emits once per minute, on the minute, until ctx is done. Each line is
// stamped with the start of the minute it covers, so every node lands exactly
// one data point per one-minute period and the CloudWatch Sum statistic gives
// cluster-wide totals.
func (e *EMFEmitter) Run(ctx context.Context) error {
	for {
		next := time.Now().Truncate(time.Minute).Add(time.Minute)
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		if err := e.emit(next.Add(-time.Minute)); err != nil {
			return err
		}
	}
}

func (e *EMFEmitter) emit(timestamp time.Time) error {
	families, err := e.pm.registry.Gather()
	if err != nil {
		return err
	}
	byName := make(map[string]*dto.MetricFamily, len(families))
	for _, mf := range families {
		byName[mf.GetName()] = mf
	}

	line := make(map[string]any, len(emfMetrics)+len(e.dimensions)+2)
	definitions := make([]map[string]string, 0, len(emfMetrics)+1)
	add := func(name, unit string, value float64) {
		line[name] = value
		definitions = append(definitions, map[string]string{"Name": name, "Unit": unit})
	}

	// Always 1: the Sum statistic gives the number of reporting nodes.
	add("Nodes", "Count", 1)

	for _, m := range emfMetrics {
		fqName := prometheus.BuildFQName(e.pm.namespace, e.pm.subsystem, m.family)
		mf, ok := byName[fqName]
		if !ok {
			// Vec metrics with no series yet are absent from Gather.
			if m.kind == emfGauge || m.kind == emfCounter {
				add(m.name, m.unit, 0)
			}
			continue
		}
		switch m.kind {
		case emfGauge:
			add(m.name, m.unit, sumFamily(mf))
		case emfCounter:
			add(m.name, m.unit, e.delta(e.prevCount, fqName, sumFamily(mf)))
		case emfMeanMillis:
			var count, sum float64
			for _, metric := range mf.GetMetric() {
				count += float64(metric.GetHistogram().GetSampleCount())
				sum += metric.GetHistogram().GetSampleSum()
			}
			dCount := e.delta(e.prevCount, fqName, count)
			dSum := e.delta(e.prevSum, fqName, sum)
			if dCount > 0 {
				add(m.name, m.unit, dSum/dCount*1000)
			}
		}
	}

	dimensionKeys := make([]string, 0, len(e.dimensions))
	for k, v := range e.dimensions {
		dimensionKeys = append(dimensionKeys, k)
		line[k] = v
	}
	line["_aws"] = map[string]any{
		"Timestamp": timestamp.UnixMilli(),
		"CloudWatchMetrics": []map[string]any{{
			"Namespace":  e.namespace,
			"Dimensions": [][]string{dimensionKeys},
			"Metrics":    definitions,
		}},
	}

	data, err := json.Marshal(line)
	if err != nil {
		return err
	}
	// One Write per line so it is not interleaved with other stdout writers.
	_, err = e.out.Write(append(data, '\n'))
	return err
}

// delta returns the increase of a cumulative value since the previous call and
// stores the new value. A drop (e.g. after Clear) restarts from zero.
func (e *EMFEmitter) delta(prev map[string]float64, key string, current float64) float64 {
	d := current - prev[key]
	if d < 0 {
		d = current
	}
	prev[key] = current
	return d
}

func sumFamily(mf *dto.MetricFamily) float64 {
	var total float64
	for _, metric := range mf.GetMetric() {
		switch {
		case metric.Gauge != nil:
			total += metric.GetGauge().GetValue()
		case metric.Counter != nil:
			total += metric.GetCounter().GetValue()
		}
	}
	return total
}
