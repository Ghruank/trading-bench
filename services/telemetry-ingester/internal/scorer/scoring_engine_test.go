package scorer

import (
	"math"
	"testing"
)

func TestCompute(t *testing.T) {
	cases := []struct {
		name        string
		in          Inputs
		wantLatency float64
		wantTPS     float64
		wantScore   float64
		wantGate    bool
	}{
		{
			name:        "flawless: sub-ms p99, 10k tps, perfect correctness",
			in:          Inputs{WorstP99Ns: 0, BestTPS: 10_000, CorrectnessRatio: 1.0},
			wantLatency: 1.0, wantTPS: 1.0,
			wantScore: 1.0, wantGate: false,
		},
		{
			name:        "p99 at 1s floors latency to 0",
			in:          Inputs{WorstP99Ns: 1_000_000_000, BestTPS: 10_000, CorrectnessRatio: 1.0},
			wantLatency: 0.0, wantTPS: 1.0,
			wantScore: 0.35 + 0.25, wantGate: false,
		},
		{
			name:        "p99 above 1s clamps latency to 0 (not negative)",
			in:          Inputs{WorstP99Ns: 5_000_000_000, BestTPS: 5_000, CorrectnessRatio: 1.0},
			wantLatency: 0.0, wantTPS: 0.5,
			wantScore: 0.35*0.5 + 0.25, wantGate: false,
		},
		{
			name:        "half-second p99, half tps target",
			in:          Inputs{WorstP99Ns: 500_000_000, BestTPS: 5_000, CorrectnessRatio: 1.0},
			wantLatency: 0.5, wantTPS: 0.5,
			wantScore: 0.40*0.5 + 0.35*0.5 + 0.25, wantGate: false,
		},
		{
			name:        "tps above target clamps to 1",
			in:          Inputs{WorstP99Ns: 0, BestTPS: 25_000, CorrectnessRatio: 1.0},
			wantLatency: 1.0, wantTPS: 1.0,
			wantScore: 1.0, wantGate: false,
		},
		{
			name:        "correctness exactly at gate (0.80) is not gated",
			in:          Inputs{WorstP99Ns: 0, BestTPS: 10_000, CorrectnessRatio: 0.80},
			wantLatency: 1.0, wantTPS: 1.0,
			wantScore: 0.40 + 0.35 + 0.25*0.80, wantGate: false,
		},
		{
			name:        "fast but wrong: gate multiplies whole score",
			in:          Inputs{WorstP99Ns: 0, BestTPS: 10_000, CorrectnessRatio: 0.50},
			wantLatency: 1.0, wantTPS: 1.0,
			// (0.40 + 0.35 + 0.25*0.50) * 0.50
			wantScore: (0.40 + 0.35 + 0.25*0.50) * 0.50, wantGate: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bd := compute(c.in)
			if !approx(bd.LatencyScore, c.wantLatency) {
				t.Errorf("latency_score = %v, want %v", bd.LatencyScore, c.wantLatency)
			}
			if !approx(bd.TPSScore, c.wantTPS) {
				t.Errorf("tps_score = %v, want %v", bd.TPSScore, c.wantTPS)
			}
			if !approx(bd.CompositeScore, c.wantScore) {
				t.Errorf("composite_score = %v, want %v", bd.CompositeScore, c.wantScore)
			}
			if bd.GateApplied != c.wantGate {
				t.Errorf("gate_applied = %v, want %v", bd.GateApplied, c.wantGate)
			}
		})
	}
}

func approx(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
