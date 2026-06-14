<script lang="ts">
	import { fade } from 'svelte/transition';
	import Header from '$lib/components/Header.svelte';
	import SparkLine from '$lib/components/SparkLine.svelte';
	import { leaderboard, eventFeed, activeRun } from '$lib/stores/leaderboard';
	import {
		formatLatency,
		p99Color,
		scoreBar,
		statusBadge,
		pct,
		clockUTC
	} from '$lib/format';

	// WS + REST seed are owned by the root layout so the connection persists
	// across navigation; this page just reads the shared stores.

	const BOT_WORKERS = 4; // fleet replica count (not exposed by the API)

	let spark: SparkLine;

	// Push the active run's live p99 into the sparkline as snapshots arrive.
	$: if (spark && $activeRun) spark.addPoint($activeRun.p99_ns / 1_000_000);

	// ── Platform stats (derived; the REST response carries no metadata block) ──
	$: totalRuns = $leaderboard.length;
	$: avgP99 = (() => {
		const v = $leaderboard.filter((e) => e.p99_ns > 0).map((e) => e.p99_ns);
		if (v.length === 0) return 0;
		return v.reduce((a, b) => a + b, 0) / v.length;
	})();

	function rankClass(i: number): string {
		if (i < 3) return 'rank-top';
		if (i < 10) return 'rank-mid';
		return 'rank-low';
	}
	function rankNum(i: number): string {
		return '#' + String(i + 1).padStart(2, '0');
	}
	function feedIcon(status: string): { icon: string; cls: string } {
		switch (status) {
			case 'running':
				return { icon: '▶', cls: 'i-run' };
			case 'completed':
				return { icon: '✓', cls: 'i-done' };
			case 'failed':
				return { icon: '✗', cls: 'i-fail' };
			default:
				return { icon: '◌', cls: 'i-queue' };
		}
	}
</script>

<div class="app">
	<Header />

	<div class="body">
		<!-- ── Main: leaderboard + sparkline ─────────────────────────────────── -->
		<div class="main">
			<div class="panel-header">
				<span>LEADERBOARD</span>
				<span class="count">{totalRuns}</span>
			</div>

			<div class="table-wrap">
				<table>
					<thead>
						<tr>
							<th>RANK</th>
							<th>CONTESTANT ID</th>
							<th>SCORE</th>
							<th>P99 LATENCY</th>
							<th>TPS</th>
							<th>CORRECTNESS</th>
							<th>STATUS</th>
							<th>DETAIL</th>
						</tr>
					</thead>
					<tbody>
						{#each $leaderboard as e, i (e.submission_id)}
							{@const bar = scoreBar(e.composite_score)}
							{@const badge = statusBadge(e.status)}
							<tr>
								<td class={rankClass(i)}>{rankNum(i)}</td>
								<td>{e.contestant_id || '—'}</td>
								<td class="score">
									<span class="bar-filled">{bar.filled}</span><span class="bar-empty"
										>{bar.empty}</span
									>
									<span class="bar-value">{e.composite_score.toFixed(3)}</span>
								</td>
								<td style="color:{p99Color(e.p99_ns)}">{formatLatency(e.p99_ns)}</td>
								<td class="tps">{e.tps_achieved ? Math.round(e.tps_achieved).toLocaleString() : '—'}</td>
								<td style="color:{e.correctness_ratio > 0.8 ? 'var(--green)' : 'var(--red)'}">
									{pct(e.correctness_ratio)}
								</td>
								<td><span class="badge {badge.cls}">[{badge.label}]</span></td>
								<td><a class="detail" href="/submission/{e.submission_id}">DETAIL →</a></td>
							</tr>
						{:else}
							<tr><td colspan="8" class="empty">AWAITING SUBMISSIONS…</td></tr>
						{/each}
					</tbody>
				</table>
			</div>

			<SparkLine
				bind:this={spark}
				active={$activeRun !== null}
				label={$activeRun?.contestant_id || $activeRun?.submission_id?.slice(0, 8) || ''}
				baseline={$activeRun ? $activeRun.p99_ns / 1_000_000 : 50}
			/>
		</div>

		<!-- ── Sidebar: event feed + platform stats ──────────────────────────── -->
		<div class="sidebar">
			<div class="feed-panel">
				<div class="panel-header">
					<span>EVENT FEED</span>
					<span class="count">{$eventFeed.length}</span>
				</div>
				<div class="feed">
					{#each $eventFeed as ev (ev.submission_id + ev.timestamp)}
						{@const fi = feedIcon(ev.status)}
						<div class="feed-line" in:fade={{ duration: 200 }}>
							<span class="ts">{clockUTC(new Date(ev.timestamp))}</span>
							<span class={fi.cls}>{fi.icon}</span>
							<span class="ev-id">{ev.submission_id.slice(0, 8)}</span>
							<span class="ev-status">{ev.status}</span>
						</div>
					{:else}
						<div class="feed-empty">no events</div>
					{/each}
				</div>
			</div>

			<div class="stats-panel">
				<div class="panel-header"><span>PLATFORM</span></div>
				<div class="stats-grid">
					<div class="cell">
						<div class="label">TOTAL RUNS</div>
						<div class="value v-amber">{totalRuns}</div>
					</div>
					<div class="cell">
						<div class="label">BOT WORKERS</div>
						<div class="value v-blue">{BOT_WORKERS}</div>
					</div>
					<div class="cell">
						<div class="label">ORDERS SENT</div>
						<div class="value v-green">—</div>
					</div>
					<div class="cell">
						<div class="label">AVG P99</div>
						<div class="value v-amber">{formatLatency(avgP99)}</div>
					</div>
				</div>
			</div>
		</div>
	</div>
</div>

<style>
	.body {
		display: flex;
		flex-direction: row;
		flex: 1;
		overflow: hidden;
	}
	.main {
		flex: 1;
		display: flex;
		flex-direction: column;
		overflow: hidden;
		border-right: 1px solid var(--border);
	}
	.table-wrap {
		flex: 1;
		overflow-y: auto;
		overflow-x: hidden;
	}
	.sidebar {
		width: 220px;
		min-width: 220px;
		display: flex;
		flex-direction: column;
		overflow: hidden;
	}

	/* rank styling */
	.rank-top {
		color: var(--amber);
		font-weight: 600;
	}
	.rank-mid {
		color: var(--text-muted);
	}
	.rank-low {
		color: var(--text-dim);
	}

	.score {
		letter-spacing: 0;
	}
	.tps {
		color: var(--blue);
	}
	.detail {
		color: var(--amber);
		font-size: 10px;
		letter-spacing: 0.5px;
	}
	.detail:hover {
		text-decoration: underline;
	}
	.empty {
		color: var(--text-dim);
		text-align: center;
		padding: 20px;
		letter-spacing: 1px;
	}

	/* event feed */
	.feed-panel {
		flex: 1;
		display: flex;
		flex-direction: column;
		overflow: hidden;
		border-bottom: 1px solid var(--border);
	}
	.feed {
		flex: 1;
		overflow-y: auto;
		padding: 4px 8px;
		font-size: 10px;
		line-height: 1.8;
	}
	.feed-line {
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.feed-line .ts {
		color: var(--text-dim);
		margin-right: 6px;
	}
	.feed-line .ev-id {
		color: var(--text-muted);
		margin: 0 5px;
	}
	.feed-line .ev-status {
		color: var(--text);
	}
	.i-run {
		color: var(--blue);
	}
	.i-done {
		color: var(--green);
	}
	.i-fail {
		color: var(--red);
	}
	.i-queue {
		color: var(--text-muted);
	}
	.feed-empty {
		color: var(--text-dim);
		padding: 8px;
	}

	/* platform stats */
	.stats-grid {
		display: grid;
		grid-template-columns: 1fr 1fr;
		grid-template-rows: 1fr 1fr;
	}
	.cell {
		padding: 8px 10px;
		border-right: 1px solid var(--border);
		border-bottom: 1px solid var(--border);
	}
	.cell:nth-child(2n) {
		border-right: none;
	}
	.cell .label {
		font-size: 9px;
		letter-spacing: 1px;
		color: var(--text-dim);
		text-transform: uppercase;
	}
	.cell .value {
		font-size: 16px;
		font-weight: 600;
		margin-top: 2px;
	}
	.v-amber {
		color: var(--amber);
	}
	.v-blue {
		color: var(--blue);
	}
	.v-green {
		color: var(--green);
	}
</style>
