package metrics

import (
	"bytes"
	"encoding/json"
	"sync"
	"time"

	"pusher/internal/constants"
	"pusher/internal/payloads"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/common/expfmt"
)

// PrometheusMetrics implements the MetricsInterface using Prometheus metrics
type PrometheusMetrics struct {
	// Configuration
	namespace     string
	subsystem     string
	labels        map[string]string
	customMetrics map[string]prometheus.Collector
	customMutex   sync.RWMutex
	registry      *prometheus.Registry

	// Connection metrics
	connectionsTotal    prometheus.Counter
	disconnectionsTotal prometheus.Counter
	activeConnections   prometheus.Gauge

	// API message metrics
	apiMessagesTotal  prometheus.Counter
	apiMessagesFailed prometheus.Counter
	apiMessageLatency prometheus.Histogram

	// WebSocket message metrics
	wsMessagesSentTotal     prometheus.Counter
	wsMessagesReceivedTotal prometheus.Counter
	wsMessageLatency        prometheus.Histogram

	// Horizontal adapter metrics
	horizontalAdapterRequestsTotal    prometheus.Counter
	horizontalAdapterRequestsReceived prometheus.Counter
	horizontalAdapterResolveTime      prometheus.Histogram
	horizontalAdapterResolvedPromises prometheus.Counter
	horizontalAdapterFailedPromises   prometheus.Counter

	// Channel metrics, labelled by app_id
	channelsTotal    *prometheus.GaugeVec
	presenceChannels *prometheus.GaugeVec
	privateChannels  *prometheus.GaugeVec
	publicChannels   *prometheus.GaugeVec

	// NATS round-trip time to the server
	natsRTT prometheus.Histogram

	// Event metrics
	eventsTotal     prometheus.Counter
	eventsByType    *prometheus.CounterVec
	eventsByChannel *prometheus.CounterVec

	// Error metrics
	errorsTotal  prometheus.Counter
	errorsByType *prometheus.CounterVec

	// Performance metrics
	responseTime prometheus.Histogram
	requestSize  prometheus.Histogram
	responseSize prometheus.Histogram
}

// NewPrometheusMetrics creates a new PrometheusMetrics instance
func NewPrometheusMetrics(namespace, subsystem string) *PrometheusMetrics {
	return NewPrometheusMetricsWithLabels(namespace, subsystem, map[string]string{})
}

// NewPrometheusMetricsWithLabels creates a new PrometheusMetrics instance with
// custom labels attached to every metric it owns.
func NewPrometheusMetricsWithLabels(namespace, subsystem string, labels map[string]string) *PrometheusMetrics {
	// Always use a custom registry to avoid duplicate registration issues
	// This prevents conflicts when multiple instances are created in tests
	registry := prometheus.NewRegistry()

	pm := &PrometheusMetrics{
		namespace:     namespace,
		subsystem:     subsystem,
		labels:        labels,
		customMetrics: make(map[string]prometheus.Collector),
		registry:      registry,
	}

	// Initialize all metrics
	pm.initializeMetrics()

	return pm
}

func (pm *PrometheusMetrics) initializeMetrics() {
	// Standard runtime metrics: go_goroutines, go_memstats_*, process_cpu_seconds_total,
	// process_resident_memory_bytes, etc.
	pm.registry.MustRegister(collectors.NewGoCollector())
	pm.registry.MustRegister(collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))

	// Connection metrics
	pm.connectionsTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "connections_total",
		Help:        "Total number of connections established",
		ConstLabels: pm.labels,
	})
	pm.registry.MustRegister(pm.connectionsTotal)

	pm.disconnectionsTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "disconnections_total",
		Help:        "Total number of disconnections",
		ConstLabels: pm.labels,
	})
	pm.registry.MustRegister(pm.disconnectionsTotal)

	pm.activeConnections = prometheus.NewGauge(prometheus.GaugeOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "active_connections",
		Help:        "Current number of active connections",
		ConstLabels: pm.labels,
	})
	pm.registry.MustRegister(pm.activeConnections)

	// API message metrics
	pm.apiMessagesTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "api_messages_total",
		Help:        "Total number of API messages processed",
		ConstLabels: pm.labels,
	})
	pm.registry.MustRegister(pm.apiMessagesTotal)

	pm.apiMessagesFailed = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "api_messages_failed_total",
		Help:        "Total number of failed API messages",
		ConstLabels: pm.labels,
	})
	pm.registry.MustRegister(pm.apiMessagesFailed)

	pm.apiMessageLatency = prometheus.NewHistogram(prometheus.HistogramOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "api_message_duration_seconds",
		Help:        "API message processing duration in seconds",
		Buckets:     prometheus.DefBuckets,
		ConstLabels: pm.labels,
	})
	pm.registry.MustRegister(pm.apiMessageLatency)

	// WebSocket message metrics
	pm.wsMessagesSentTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "ws_messages_sent_total",
		Help:        "Total number of WebSocket messages sent",
		ConstLabels: pm.labels,
	})
	pm.registry.MustRegister(pm.wsMessagesSentTotal)

	pm.wsMessagesReceivedTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "ws_messages_received_total",
		Help:        "Total number of WebSocket messages received",
		ConstLabels: pm.labels,
	})
	pm.registry.MustRegister(pm.wsMessagesReceivedTotal)

	pm.wsMessageLatency = prometheus.NewHistogram(prometheus.HistogramOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "ws_message_duration_seconds",
		Help:        "WebSocket message processing duration in seconds",
		Buckets:     prometheus.DefBuckets,
		ConstLabels: pm.labels,
	})
	pm.registry.MustRegister(pm.wsMessageLatency)

	// Horizontal adapter metrics
	pm.horizontalAdapterRequestsTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "horizontal_adapter_requests_total",
		Help:        "Total number of horizontal adapter requests sent",
		ConstLabels: pm.labels,
	})
	pm.registry.MustRegister(pm.horizontalAdapterRequestsTotal)

	pm.horizontalAdapterRequestsReceived = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "horizontal_adapter_requests_received_total",
		Help:        "Total number of horizontal adapter requests received",
		ConstLabels: pm.labels,
	})
	pm.registry.MustRegister(pm.horizontalAdapterRequestsReceived)

	pm.horizontalAdapterResolveTime = prometheus.NewHistogram(prometheus.HistogramOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "horizontal_adapter_resolve_duration_seconds",
		Help:        "Horizontal adapter resolve time in seconds",
		Buckets:     prometheus.DefBuckets,
		ConstLabels: pm.labels,
	})
	pm.registry.MustRegister(pm.horizontalAdapterResolveTime)

	pm.horizontalAdapterResolvedPromises = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "horizontal_adapter_resolved_promises_total",
		Help:        "Total number of resolved horizontal adapter promises",
		ConstLabels: pm.labels,
	})
	pm.registry.MustRegister(pm.horizontalAdapterResolvedPromises)

	pm.horizontalAdapterFailedPromises = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "horizontal_adapter_failed_promises_total",
		Help:        "Total number of failed horizontal adapter promises",
		ConstLabels: pm.labels,
	})
	pm.registry.MustRegister(pm.horizontalAdapterFailedPromises)

	// Channel metrics
	pm.channelsTotal = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "channels_total",
		Help:        "Total number of channels",
		ConstLabels: pm.labels,
	}, []string{"app_id"})
	pm.registry.MustRegister(pm.channelsTotal)

	pm.presenceChannels = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "presence_channels_total",
		Help:        "Total number of presence channels",
		ConstLabels: pm.labels,
	}, []string{"app_id"})
	pm.registry.MustRegister(pm.presenceChannels)

	pm.privateChannels = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "private_channels_total",
		Help:        "Total number of private channels",
		ConstLabels: pm.labels,
	}, []string{"app_id"})
	pm.registry.MustRegister(pm.privateChannels)

	pm.publicChannels = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "public_channels_total",
		Help:        "Total number of public channels",
		ConstLabels: pm.labels,
	}, []string{"app_id"})
	pm.registry.MustRegister(pm.publicChannels)

	pm.natsRTT = prometheus.NewHistogram(prometheus.HistogramOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "nats_rtt_seconds",
		Help:        "Round-trip time between this node and the NATS server in seconds",
		Buckets:     []float64{.0005, .001, .0025, .005, .01, .025, .05, .1, .25, .5, 1},
		ConstLabels: pm.labels,
	})
	pm.registry.MustRegister(pm.natsRTT)

	// Event metrics
	pm.eventsTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "events_total",
		Help:        "Total number of events processed",
		ConstLabels: pm.labels,
	})
	pm.registry.MustRegister(pm.eventsTotal)

	pm.eventsByType = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "events_by_type_total",
		Help:        "Total number of events by type",
		ConstLabels: pm.labels,
	}, []string{"event_type", "app_id"})
	pm.registry.MustRegister(pm.eventsByType)

	pm.eventsByChannel = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "events_by_channel_total",
		Help:        "Total number of events by channel",
		ConstLabels: pm.labels,
	}, []string{"channel", "app_id"})
	pm.registry.MustRegister(pm.eventsByChannel)

	// Error metrics
	pm.errorsTotal = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "errors_total",
		Help:        "Total number of errors",
		ConstLabels: pm.labels,
	})
	pm.registry.MustRegister(pm.errorsTotal)

	pm.errorsByType = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "errors_by_type_total",
		Help:        "Total number of errors by type",
		ConstLabels: pm.labels,
	}, []string{"error_type", "app_id"})
	pm.registry.MustRegister(pm.errorsByType)

	// Performance metrics
	pm.responseTime = prometheus.NewHistogram(prometheus.HistogramOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "response_duration_seconds",
		Help:        "Response time in seconds",
		Buckets:     prometheus.DefBuckets,
		ConstLabels: pm.labels,
	})
	pm.registry.MustRegister(pm.responseTime)

	pm.requestSize = prometheus.NewHistogram(prometheus.HistogramOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "request_size_bytes",
		Help:        "Request size in bytes",
		Buckets:     prometheus.ExponentialBuckets(100, 10, 8),
		ConstLabels: pm.labels,
	})
	pm.registry.MustRegister(pm.requestSize)

	pm.responseSize = prometheus.NewHistogram(prometheus.HistogramOpts{
		Namespace:   pm.namespace,
		Subsystem:   pm.subsystem,
		Name:        "response_size_bytes",
		Help:        "Response size in bytes",
		Buckets:     prometheus.ExponentialBuckets(100, 10, 8),
		ConstLabels: pm.labels,
	})
	pm.registry.MustRegister(pm.responseSize)

}

func (pm *PrometheusMetrics) MarkNewConnection(appId constants.AppID) {
	pm.connectionsTotal.Inc()
	pm.activeConnections.Inc()
}

func (pm *PrometheusMetrics) MarkDisconnection(appId constants.AppID) {
	pm.disconnectionsTotal.Inc()
	pm.activeConnections.Dec()
}

func (pm *PrometheusMetrics) MarkApiMessage(appId constants.AppID, incomingMessage *payloads.PusherApiMessage, sentMessage any) {
	pm.apiMessagesTotal.Inc()

	// Record event by type
	if incomingMessage != nil {
		pm.eventsByType.WithLabelValues(incomingMessage.Name, string(appId)).Inc()
		pm.eventsByChannel.WithLabelValues(incomingMessage.Channel, string(appId)).Inc()
	}

	pm.eventsTotal.Inc()
}

func (pm *PrometheusMetrics) MarkWsMessageSent(appId constants.AppID, sentMessage any) {
	pm.wsMessagesSentTotal.Inc()
}

func (pm *PrometheusMetrics) MarkWsMessageReceived(appId constants.AppID, message any) {
	pm.wsMessagesReceivedTotal.Inc()
}

func (pm *PrometheusMetrics) TrackHorizontalAdapterResolveTime(appId constants.AppID, time int64) {
	pm.horizontalAdapterResolveTime.Observe(float64(time) / 1000000000.0) // Convert nanoseconds to seconds
}

func (pm *PrometheusMetrics) TrackHorizontalAdapterResolvedPromises(appId constants.AppID, resolved bool) {
	if resolved {
		pm.horizontalAdapterResolvedPromises.Inc()
	} else {
		pm.horizontalAdapterFailedPromises.Inc()
	}
}

func (pm *PrometheusMetrics) MarkHorizontalAdapterRequestSent(appId constants.AppID) {
	pm.horizontalAdapterRequestsTotal.Inc()
}

func (pm *PrometheusMetrics) MarkHorizontalAdapterRequestReceived(appId constants.AppID) {
	pm.horizontalAdapterRequestsReceived.Inc()
}

func (pm *PrometheusMetrics) GetMetricsAsPlainText() string {
	// Gather all metrics from the custom registry
	gatherer := prometheus.Gatherer(pm.registry)

	// Collect all metrics
	metricFamilies, err := gatherer.Gather()
	if err != nil {
		return "# Error gathering metrics: " + err.Error()
	}

	// Create a buffer to write the metrics
	var buf bytes.Buffer

	// Write metrics in Prometheus exposition format
	for _, mf := range metricFamilies {
		_, _ = expfmt.MetricFamilyToText(&buf, mf)
	}

	return buf.String()
}

func (pm *PrometheusMetrics) GetMetricsAsJson() []byte {
	// Collect all metrics and return as JSON
	metrics := make(map[string]any)

	// This is a simplified version - in practice, you'd collect from the registry
	metrics["timestamp"] = time.Now().Unix()
	metrics["namespace"] = pm.namespace
	metrics["subsystem"] = pm.subsystem

	jsonData, _ := json.Marshal(metrics)
	return jsonData
}

func (pm *PrometheusMetrics) Clear() {
	// Note: Prometheus metrics are typically not cleared in production
	// This is mainly for testing purposes
	pm.activeConnections.Set(0)
	pm.channelsTotal.Reset()
	pm.presenceChannels.Reset()
	pm.privateChannels.Reset()
	pm.publicChannels.Reset()
}

// Additional helper methods for more granular control

// SetActiveConnections sets the current number of active connections
func (pm *PrometheusMetrics) SetActiveConnections(count float64) {
	pm.activeConnections.Set(count)
}

// SetChannelCounts sets the occupied channel counts for one app
func (pm *PrometheusMetrics) SetChannelCounts(appId constants.AppID, counts ChannelCounts) {
	app := string(appId)
	pm.channelsTotal.WithLabelValues(app).Set(float64(counts.Total))
	pm.presenceChannels.WithLabelValues(app).Set(float64(counts.Presence))
	pm.privateChannels.WithLabelValues(app).Set(float64(counts.Private))
	pm.publicChannels.WithLabelValues(app).Set(float64(counts.Public))
}

// ObserveNatsRTT records one round-trip time measurement to the NATS server
func (pm *PrometheusMetrics) ObserveNatsRTT(rtt time.Duration) {
	pm.natsRTT.Observe(rtt.Seconds())
}

// MarkError increments error counters
func (pm *PrometheusMetrics) MarkError(errorType string, appId constants.AppID) {
	pm.errorsTotal.Inc()
	pm.errorsByType.WithLabelValues(errorType, string(appId)).Inc()
}

// ObserveResponseTime records response time
func (pm *PrometheusMetrics) ObserveResponseTime(duration time.Duration) {
	pm.responseTime.Observe(duration.Seconds())
}

// ObserveRequestSize records request size
func (pm *PrometheusMetrics) ObserveRequestSize(size int) {
	pm.requestSize.Observe(float64(size))
}

// ObserveResponseSize records response size
func (pm *PrometheusMetrics) ObserveResponseSize(size int) {
	pm.responseSize.Observe(float64(size))
}

// AddCustomMetric adds a custom metric
func (pm *PrometheusMetrics) AddCustomMetric(name string, collector prometheus.Collector) {
	pm.customMutex.Lock()
	defer pm.customMutex.Unlock()
	pm.customMetrics[name] = collector
}

// GetCustomMetric retrieves a custom metric
func (pm *PrometheusMetrics) GetCustomMetric(name string) (prometheus.Collector, bool) {
	pm.customMutex.RLock()
	defer pm.customMutex.RUnlock()
	collector, exists := pm.customMetrics[name]
	return collector, exists
}

// GetNamespace returns the metrics namespace
func (pm *PrometheusMetrics) GetNamespace() string {
	return pm.namespace
}

// GetSubsystem returns the metrics subsystem
func (pm *PrometheusMetrics) GetSubsystem() string {
	return pm.subsystem
}

// GetLabels returns the metrics labels
func (pm *PrometheusMetrics) GetLabels() map[string]string {
	return pm.labels
}

// GetRegistry returns the metrics registry
func (pm *PrometheusMetrics) GetRegistry() *prometheus.Registry {
	return pm.registry
}
