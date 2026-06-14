<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/stores';
	import { PUBLIC_API_URL } from '$env/static/public';
	import Header from '$lib/components/Header.svelte';
	import LatencyHistogram from '$lib/components/LatencyHistogram.svelte';
	import { scoreBar, formatLatency } from '$lib/format';
	import type { SubmissionDetail, ProfileResult } from '$lib/stores/leaderboard';

	const id = $page.params.id;

	let detail: SubmissionDetail | null = null;
	let loading = true;
	let error = '';

	onMount(async () => {
		try {
			const r = await fetch(`${PUBLIC_API_URL}/api/v1/submission/${id}`);
			if (r.status === 404) {
				error = 'SUBMISSION NOT FOUND';
			} else if (!r.ok) {
				error = `ERROR ${r.status}`;
			} else {
				detail = await r.json();
			}
		} catch {
			error = 'CONNECTION FAILED';
		} finally {
			loading = false;
		}
	});

	const num = (v: string | undefined): number => parseFloat(v ?? '0') || 0;

	const profileRows: [string, string][] = [
		['STEADY', 'steady'],
		['STEP-UP', 'stepup'],
		['SPIKE', 'spike']
	];

	$: sb = detail?.score_breakdown ?? {};
	$: composite = num(sb.composite_score);
	$: breakdown = [
		{ label: 'LATENCY SCORE', value: num(sb.latency_score) },
		{ label: 'TPS SCORE', value: num(sb.tps_score) },
		{ label: 'CORRECTNESS', value: num(sb.correctness_ratio) }
	];

	// Pick a profile with data for the histogram (prefer the spike profile).
	$: histo = pickProfile(detail?.profile_results);
	function pickProfile(pr?: Record<string, ProfileResult>) {
		if (!pr) return { p50: 0, p90: 0, p99: 0 };
		const p = pr.spike ?? pr.stepup ?? pr.steady ?? Object.values(pr)[0];
		if (!p) return { p50: 0, p90: 0, p99: 0 };
		return { p50: p.p50_ns / 1e6, p90: p.p90_ns / 1e6, p99: p.p99_ns / 1e6 };
	}

	$: cd = detail?.correctness_detail ?? null;
	const cdNum = (k: string): string => {
		if (!cd || cd[k] === undefined) return '—';
		const v = cd[k];
		return typeof v === 'number' ? v.toLocaleString() : String(v);
	};
</script>

<div class="app">
	<Header />

	<div class="page">
		<a class="back" href="/">← LEADERBOARD</a>

		{#if loading}
			<div class="msg">LOADING…</div>
		{:else if error}
			<div class="msg err">{error}</div>
		{:else if detail}
			<div class="meta">
				<span class="cid">{detail.contestant_id || '—'}</span>
				<span class="sid">{detail.submission_id}</span>
			</div>

			<!-- Hero composite score -->
			<div class="hero">
				<div class="hero-score">{composite.toFixed(3)}</div>
				<div class="hero-label">COMPOSITE SCORE</div>
			</div>

			<!-- Score breakdown bars -->
			<div class="panel-header"><span>SCORE BREAKDOWN</span></div>
			<div class="breakdown">
				{#each breakdown as b}
					{@const bar = scoreBar(b.value, 20)}
					<div class="bd-row">
						<span class="bd-label">{b.label}</span>
						<span class="bd-bar"
							><span class="bar-filled">{bar.filled}</span><span class="bar-empty"
								>{bar.empty}</span
							></span
						>
						<span class="bar-value">{b.value.toFixed(2)}</span>
					</div>
				{/each}
			</div>

			<!-- Profile comparison -->
			<div class="panel-header"><span>PROFILE COMPARISON</span></div>
			<table>
				<thead>
					<tr><th>PROFILE</th><th>P50</th><th>P90</th><th>P99</th><th>TPS</th></tr>
				</thead>
				<tbody>
					{#each profileRows as [label, key]}
						{@const pr = detail.profile_results?.[key]}
						<tr>
							<td class="pname">{label}</td>
							<td>{pr ? formatLatency(pr.p50_ns) : '—'}</td>
							<td>{pr ? formatLatency(pr.p90_ns) : '—'}</td>
							<td>{pr ? formatLatency(pr.p99_ns) : '—'}</td>
							<td class="tps">{pr ? Math.round(pr.tps).toLocaleString() : '—'}</td>
						</tr>
					{/each}
				</tbody>
			</table>

			<!-- HDR latency histogram -->
			<div class="panel-header"><span>LATENCY DISTRIBUTION</span></div>
			<LatencyHistogram p50={histo.p50} p90={histo.p90} p99={histo.p99} />

			<!-- Correctness detail -->
			<div class="panel-header"><span>CORRECTNESS DETAIL</span></div>
			<div class="cd-grid">
				<div class="cell">
					<div class="label">REFERENCE FILLS</div>
					<div class="value v-amber">{cdNum('reference_fill_count')}</div>
				</div>
				<div class="cell">
					<div class="label">MATCHED</div>
					<div class="value v-green">{cdNum('matched_fills')}</div>
				</div>
				<div class="cell">
					<div class="label">PHANTOM</div>
					<div class="value v-red">{cdNum('phantom_fills')}</div>
				</div>
				<div class="cell">
					<div class="label">RATIO</div>
					<div class="value v-amber">{cdNum('correctness_ratio')}</div>
				</div>
			</div>
		{/if}
	</div>
</div>

<style>
	.page {
		flex: 1;
		overflow-y: auto;
		padding: 0 0 40px;
	}
	.back {
		display: inline-block;
		color: var(--amber);
		font-size: 11px;
		letter-spacing: 1px;
		padding: 10px 12px;
	}
	.back:hover {
		text-decoration: underline;
	}
	.msg {
		color: var(--text-muted);
		padding: 40px;
		text-align: center;
		letter-spacing: 1px;
	}
	.msg.err {
		color: var(--red);
	}
	.meta {
		display: flex;
		justify-content: space-between;
		padding: 0 14px;
		font-size: 11px;
	}
	.meta .cid {
		color: var(--text);
	}
	.meta .sid {
		color: var(--text-dim);
	}

	.hero {
		text-align: center;
		padding: 24px 0 28px;
	}
	.hero-score {
		font-size: 48px;
		font-weight: 700;
		color: var(--amber);
		line-height: 1;
	}
	.hero-label {
		font-size: 10px;
		letter-spacing: 3px;
		color: var(--text-muted);
		margin-top: 8px;
	}

	.breakdown {
		padding: 10px 14px;
	}
	.bd-row {
		display: flex;
		align-items: center;
		gap: 14px;
		font-size: 12px;
		padding: 3px 0;
	}
	.bd-label {
		width: 130px;
		color: var(--text-muted);
		font-size: 10px;
		letter-spacing: 1px;
	}
	.bd-bar {
		letter-spacing: 0;
	}

	.pname {
		letter-spacing: 1px;
		color: var(--text);
	}
	.tps {
		color: var(--blue);
	}

	/* table padding consistent with global table styles; width capped for reading */
	table {
		max-width: 640px;
	}
	.breakdown,
	.cd-grid,
	.panel-header {
		max-width: 640px;
	}

	.cd-grid {
		display: grid;
		grid-template-columns: repeat(4, 1fr);
		border-left: 1px solid var(--border);
	}
	.cd-grid .cell {
		padding: 10px 12px;
		border-right: 1px solid var(--border);
		border-bottom: 1px solid var(--border);
	}
	.cell .label {
		font-size: 9px;
		letter-spacing: 1px;
		color: var(--text-dim);
	}
	.cell .value {
		font-size: 16px;
		font-weight: 600;
		margin-top: 4px;
	}
	.v-amber {
		color: var(--amber);
	}
	.v-green {
		color: var(--green);
	}
	.v-red {
		color: var(--red);
	}
</style>
