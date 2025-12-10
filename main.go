package main

import (
	"context"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Node struct {
	ID            string   `json:"ID"`
	HostName      string   `json:"HostName"`
	DNSName       string   `json:"DNSName"`
	OS            string   `json:"OS"`
	TailscaleIPs  []string `json:"TailscaleIPs"`
	AllowedIPs    []string `json:"AllowedIPs"`
	PrimaryRoutes []string `json:"PrimaryRoutes"`
	RxBytes       float64  `json:"RxBytes"`
	TxBytes       float64  `json:"TxBytes"`
	LastSeen      string   `json:"LastSeen"`
	Online        bool     `json:"Online"`
	ExitNode      bool     `json:"ExitNode"`
}

type Status struct {
	Version      string          `json:"Version"`
	BackendState string          `json:"BackendState"`
	TailscaleIPs []string        `json:"TailscaleIPs"`
	Self         Node            `json:"Self"`
	Peer         map[string]Node `json:"Peer"`
}

type TailscaleMetrics struct {
	RxBytes  *prometheus.GaugeVec
	TxBytes  *prometheus.GaugeVec
	LastSeen *prometheus.GaugeVec
	Online   *prometheus.GaugeVec
	ExitNode *prometheus.GaugeVec
	Info     *prometheus.GaugeVec
}

func newTailscaleMetrics(reg *prometheus.Registry) *TailscaleMetrics {
	nodeLabels := []string{"from", "id", "hostname", "dnsname", "os", "ipv4", "ipv6"}

	m := &TailscaleMetrics{
		RxBytes: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "tailscale_rx_bytes",
			Help: "Received bytes per node",
		}, nodeLabels),

		TxBytes: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "tailscale_tx_bytes",
			Help: "Transmitted bytes per node",
		}, nodeLabels),

		LastSeen: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "tailscale_last_seen_timestamp",
			Help: "Last seen ago (Unix seconds)",
		}, nodeLabels),

		Online: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "tailscale_online",
			Help: "Whether this node is online",
		}, nodeLabels),

		ExitNode: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "tailscale_exitnode",
			Help: "Whether this node is an exit node",
		}, nodeLabels),

		Info: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "tailscale_info",
			Help: "Informational labels like AllowedIPs or PrimaryRoutes",
		}, []string{"from", "id", "hostname", "type", "value"}),
	}

	reg.MustRegister(m.RxBytes, m.TxBytes, m.LastSeen, m.Online, m.ExitNode, m.Info)
	return m
}

func toUnixTime(s string) time.Time {
	if s == "" || s == "0001-01-01T00:00:00Z" {
		return time.Unix(0, 0)
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Unix(0, 0)
	}
	return t
}

func updateMetrics(m *TailscaleMetrics) {
	socket := "/run/tailscale/tailscaled.sock"
	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
				return net.Dial("unix", socket)
			},
		},
		Timeout: 3 * time.Second,
	}

	for {
		resp, err := client.Get("http://local-tailscaled.sock/localapi/v0/status")
		if err != nil {
			log.Println("error querying tailscaled:", err)
			time.Sleep(5 * time.Second)
			continue
		}

		var status Status
		if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
			log.Println("decode error:", err)
			time.Sleep(5 * time.Second)
			_ = resp.Body.Close()
			continue
		}
		_ = resp.Body.Close()

		from := status.Self.HostName

		// clear previous metrics
		m.RxBytes.Reset()
		m.TxBytes.Reset()
		m.LastSeen.Reset()
		m.Online.Reset()
		m.ExitNode.Reset()
		m.Info.Reset()

		nodes := []Node{status.Self}
		for _, node := range status.Peer {
			nodes = append(nodes, node)
		}

		now := time.Now()

		for _, node := range nodes {
			ipv4, ipv6 := "", ""
			if len(node.TailscaleIPs) > 0 {
				ipv4 = node.TailscaleIPs[0]
			}
			if len(node.TailscaleIPs) > 1 {
				ipv6 = node.TailscaleIPs[1]
			}

			lbl := prometheus.Labels{
				"from":     from,
				"id":       node.ID,
				"hostname": node.HostName,
				"dnsname":  node.DNSName,
				"os":       node.OS,
				"ipv4":     ipv4,
				"ipv6":     ipv6,
			}

			m.RxBytes.With(lbl).Set(node.RxBytes)
			m.TxBytes.With(lbl).Set(node.TxBytes)
			m.LastSeen.With(lbl).Set(float64(now.UnixMilli() - toUnixTime(node.LastSeen).UnixMilli()))
			m.Online.With(lbl).Set(bool2float(node.Online))
			m.ExitNode.With(lbl).Set(bool2float(node.ExitNode))

			for _, v := range node.PrimaryRoutes {
				m.Info.With(prometheus.Labels{
					"from":     from,
					"id":       node.ID,
					"hostname": node.HostName,
					"type":     "PrimaryRoute",
					"value":    v,
				}).Set(1)
			}
		}

		time.Sleep(5 * time.Second)
	}
}

func bool2float(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func main() {
	reg := prometheus.NewRegistry()
	metrics := newTailscaleMetrics(reg)

	go updateMetrics(metrics)

	http.Handle("/metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))
	log.Println("Serving metrics at :9090/metrics")
	log.Fatal(http.ListenAndServe(":9090", nil))
}
