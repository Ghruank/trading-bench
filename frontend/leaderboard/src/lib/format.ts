// Shared formatting + color helpers, used across the leaderboard and drill-down.

/** Format a nanosecond latency as "Xms" or "X.Xs". */
export function formatLatency(ns: number): string {
	if (!ns || ns <= 0) return '—';
	const ms = ns / 1_000_000;
	if (ms < 1000) return `${Math.round(ms)}ms`;
	return `${(ms / 1000).toFixed(1)}s`;
}

/** CSS color (a var reference) for a p99 latency by severity. */
export function p99Color(ns: number): string {
	const ms = ns / 1_000_000;
	if (ms < 100) return 'var(--text)';
	if (ms <= 500) return 'var(--orange)';
	return 'var(--red)';
}

/** Build an ASCII block bar: { filled, empty } strings for a 0..1 score. */
export function scoreBar(score: number, width = 10): { filled: string; empty: string } {
	const s = Math.max(0, Math.min(1, score || 0));
	const n = Math.round(s * width);
	return { filled: '█'.repeat(n), empty: '░'.repeat(width - n) };
}

/** Map a backend status to a badge label + css class. */
export function statusBadge(status: string): { label: string; cls: string } {
	switch (status) {
		case 'running':
			return { label: 'LIVE', cls: 'live' };
		case 'completed':
			return { label: 'DONE', cls: 'done' };
		case 'failed':
			return { label: 'FAIL', cls: 'fail' };
		case 'queued':
		case 'building':
		case 'starting':
		default:
			return { label: 'BUILD', cls: 'build' };
	}
}

/** Format a 0..1 ratio as a percentage string. */
export function pct(ratio: number): string {
	return `${Math.round((ratio || 0) * 100)}%`;
}

/** Format a UTC timestamp (or now) as HH:MM:SS. */
export function clockUTC(d: Date = new Date()): string {
	return d.toISOString().slice(11, 19);
}
