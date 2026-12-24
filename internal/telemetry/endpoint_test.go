package telemetry

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// Every form of the endpoint must reach the collector, in plain text or over TLS as the form says.
// Only the first bytes sent to it are looked at.
func TestOTLPEndpoint_EveryFormReachesTheCollector(t *testing.T) {
	const (
		plain        = "PRI"          // the HTTP/2 preface
		tlsHandshake = "\x16\x03\x01" // a TLS ClientHello
	)
	exporters := map[string]func(ctx context.Context, endpoint string){
		"traces": func(ctx context.Context, endpoint string) {
			exp, err := otlptracegrpc.New(ctx, traceEndpointOptions(endpoint)...)
			if err == nil {
				_ = exp.ExportSpans(ctx, tracetest.SpanStubs{{Name: "test"}}.Snapshots())
			}
		},
		"metrics": func(ctx context.Context, endpoint string) {
			exp, err := otlpmetricgrpc.New(ctx, metricEndpointOptions(endpoint)...)
			if err == nil {
				_ = exp.Export(ctx, &metricdata.ResourceMetrics{})
			}
		},
	}
	for _, tc := range []struct{ prefix, want string }{
		{"", plain},
		{"http://", plain},
		{"https://", tlsHandshake},
		{"HTTPS://", tlsHandshake},
		{"dns:///", plain}, // a gRPC target
	} {
		for signal, export := range exporters {
			t.Run(signal+" "+tc.prefix+"host:port", func(t *testing.T) {
				collector, err := net.Listen("tcp", "127.0.0.1:0")
				require.NoError(t, err)
				defer collector.Close()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				go export(ctx, tc.prefix+collector.Addr().String())

				require.NoError(t, collector.(*net.TCPListener).SetDeadline(time.Now().Add(5*time.Second)))
				conn, err := collector.Accept()
				require.NoError(t, err, "nothing connected to the collector")
				defer conn.Close()
				got := make([]byte, len(tc.want))
				_, err = io.ReadFull(conn, got)
				require.NoError(t, err)
				require.Equal(t, tc.want, string(got))
			})
		}
	}
}
