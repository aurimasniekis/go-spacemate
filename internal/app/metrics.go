package app

import (
	"context"
	"database/sql"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/aurimasniekis/go-x/buildinfo"
	"github.com/aurimasniekis/go-x/metrics"

	"github.com/aurimasniekis/go-spacemate/internal/chat"
	"github.com/aurimasniekis/go-spacemate/internal/config"
	"github.com/aurimasniekis/go-spacemate/internal/store"
)

func (a *App) wireMetrics(info buildinfo.Info) error {
	var err error
	a.metrics, err = metrics.New(config.Ident(), metrics.WithLogger(a.log),
		metrics.WithBuildInfo(metrics.BuildInfo{Version: info.Version, Revision: info.Commit}))
	if err != nil {
		return err
	}
	if err := a.metrics.RegisterStoreSizes(a.Store.Sizes); err != nil {
		return err
	}
	desc := func(name, help string, labels ...string) *prometheus.Desc {
		return prometheus.NewDesc(prometheus.BuildFQName(a.metrics.Namespace(), "", name), help, labels, nil)
	}
	a.Jobs.Observe = func(name string, started time.Time, err error) { a.metrics.JobRun(name, time.Since(started), err) }
	answers := prometheus.NewHistogramVec(prometheus.HistogramOpts{Namespace: a.metrics.Namespace(), Name: "assistant_answer_seconds", Help: "Time the assistant took, by platform and outcome.",
		Buckets: []float64{1, 2, 5, 10, 20, 40, 80, 160, 320}}, []string{"platform", "outcome"})
	cost := prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: a.metrics.Namespace(), Name: "assistant_cost_usd_total", Help: "What the answers cost, as Claude Code estimates it."}, []string{"platform"})
	a.Chat.Observe = func(platform, outcome string, used chat.Answer, took time.Duration) {
		answers.WithLabelValues(platform, outcome).Observe(took.Seconds())
		cost.WithLabelValues(platform).Add(used.CostUSD)
	}
	return a.metrics.Register(answers, cost, &collector{a: a,
		tasks:      desc("task_deliveries", "Approved tasks by how far their way to SpaceMan got.", "state"),
		stuck:      desc("task_deliveries_undecided", "Deliveries that wait for a reviewer."),
		deliveries: desc("webhook_deliveries", "Stored webhook deliveries by status.", "status"),
		outbox:     desc("pulse_outbox_pending", "Events waiting to be published to Pulse."),
		questions:  desc("space_questions", "Questions to projects' spaces that are kept, by state.", "state"),
	})
}

// collector reads the state of event delivery at scrape time.
type collector struct {
	a                  *App
	deliveries, outbox *prometheus.Desc
	tasks, stuck       *prometheus.Desc
	questions          *prometheus.Desc
}

// Describe implements prometheus.Collector.
func (c *collector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{c.deliveries, c.outbox, c.tasks, c.stuck, c.questions} {
		ch <- d
	}
}

// Collect implements prometheus.Collector. What cannot be read is logged and
// left out.
func (c *collector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	count := func(what *prometheus.Desc, query string) {
		type group struct {
			name string
			n    float64
		}
		rows, err := c.a.Store.Read().QueryContext(ctx, query)
		groups, err := store.Collect(rows, err, func(r *sql.Rows) (g group, err error) {
			err = r.Scan(&g.name, &g.n)
			return g, err
		})
		if err != nil {
			c.a.log.Warn("metrics: count rows", "error", err)
		}
		for _, g := range groups {
			ch <- prometheus.MustNewConstMetric(what, prometheus.GaugeValue, g.n, g.name)
		}
	}
	if c.a.Webhooks != nil {
		count(c.deliveries, `SELECT status, count(*) FROM webhook_deliveries GROUP BY status`)
	}
	count(c.tasks, `SELECT state, count(*) FROM deliveries GROUP BY state`)
	count(c.questions, `SELECT state, count(*) FROM space_questions GROUP BY state`)
	var stuck float64
	if err := c.a.Store.Read().QueryRowContext(ctx, `SELECT count(*) FROM deliveries WHERE needs_admin = 1`).Scan(&stuck); err != nil {
		c.a.log.Warn("metrics: count undecided deliveries", "error", err)
	} else {
		ch <- prometheus.MustNewConstMetric(c.stuck, prometheus.GaugeValue, stuck)
	}
	if c.a.relay != nil {
		st, err := c.a.relay.Status(ctx)
		if err != nil {
			c.a.log.Warn("metrics: read the outbox", "error", err)
			return
		}
		ch <- prometheus.MustNewConstMetric(c.outbox, prometheus.GaugeValue, float64(st.Pending))
	}
}
