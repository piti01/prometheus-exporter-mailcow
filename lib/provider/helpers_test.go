package provider

import (
	"bytes"
	"sort"
	"strings"

	"github.com/mailcow/prometheus-exporter/lib/mailcowApi"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/expfmt"
)

func fakeClientForProvide() mailcowApi.MailcowApiClient {
	return mailcowApi.MailcowApiClient{}
}

type multiCollector []prometheus.Collector

func (m multiCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, c := range m {
		c.Describe(ch)
	}
}

func (m multiCollector) Collect(ch chan<- prometheus.Metric) {
	for _, c := range m {
		c.Collect(ch)
	}
}

func collectorsOf(cols []prometheus.Collector) prometheus.Collector {
	return multiCollector(cols)
}

// toFloat64 returns the value of a collector exposing exactly one metric.
func toFloat64(c prometheus.Collector) float64 {
	ch := make(chan prometheus.Metric, 10)
	c.Collect(ch)
	close(ch)
	m := <-ch
	var pb dto.Metric
	_ = m.Write(&pb)
	switch {
	case pb.Counter != nil:
		return pb.Counter.GetValue()
	case pb.Gauge != nil:
		return pb.Gauge.GetValue()
	}
	return -1
}

// collectAndFormat renders collectors in text exposition format, optionally
// filtered by metric names.
func collectAndFormat(c prometheus.Collector, names ...string) (string, error) {
	reg := prometheus.NewPedanticRegistry()
	if err := reg.Register(c); err != nil {
		return "", err
	}
	mfs, err := reg.Gather()
	if err != nil {
		return "", err
	}
	sort.Slice(mfs, func(i, j int) bool { return mfs[i].GetName() < mfs[j].GetName() })
	var buf bytes.Buffer
	for _, mf := range mfs {
		if len(names) > 0 {
			keep := false
			for _, n := range names {
				if mf.GetName() == n {
					keep = true
				}
			}
			if !keep {
				continue
			}
		}
		if _, err := expfmt.MetricFamilyToText(&buf, mf); err != nil {
			return "", err
		}
	}
	return strings.TrimSpace(buf.String()), nil
}
