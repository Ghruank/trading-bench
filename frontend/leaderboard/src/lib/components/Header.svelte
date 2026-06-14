<script lang="ts">
	import { onMount, onDestroy } from 'svelte';
	import { connected, leaderboard } from '$lib/stores/leaderboard';
	import { clockUTC } from '$lib/format';

	// Service count is not exposed by the API; the platform runs 9 services
	// (upload-api, sandbox-runner, bot-coordinator, bot-worker, telemetry-ingester,
	// leaderboard-api, redpanda, timescaledb, redis).
	const SERVICES = 9;

	let now = clockUTC();
	let timer: ReturnType<typeof setInterval>;

	onMount(() => {
		timer = setInterval(() => (now = clockUTC()), 1000);
	});
	onDestroy(() => clearInterval(timer));
</script>

<header>
	<div class="title">IICPC TRADING BENCH</div>

	<a class="nav" href="/submit">SUBMIT</a>

	<div class="live">
		{#if $connected}
			<span class="dot"></span><span class="live-on">LIVE</span>
		{:else}
			<span class="dot off"></span><span class="live-off">DISCONNECTED</span>
		{/if}
	</div>

	<div class="spacer"></div>

	<div class="stat"><span class="k">SVC</span> <span class="v">{SERVICES}</span></div>
	<div class="stat"><span class="k">SUBMISSIONS</span> <span class="v">{$leaderboard.length}</span></div>

	<div class="clock">{now} UTC</div>
</header>

<style>
	header {
		height: 34px;
		min-height: 34px;
		background: var(--bg-panel);
		border-bottom: 1px solid var(--amber);
		display: flex;
		align-items: center;
		gap: 18px;
		padding: 0 12px;
		font-size: 12px;
	}
	.title {
		color: var(--amber);
		letter-spacing: 2px;
		font-weight: 600;
	}
	.nav {
		color: var(--text-muted);
		font-size: 11px;
		letter-spacing: 1.5px;
		border: 1px solid var(--border);
		padding: 2px 8px;
		transition: border-color 0.1s, color 0.1s;
	}
	.nav:hover {
		color: var(--amber);
		border-color: var(--amber);
	}
	.live {
		display: flex;
		align-items: center;
		gap: 6px;
		font-size: 10px;
		letter-spacing: 1px;
	}
	.dot {
		width: 7px;
		height: 7px;
		background: var(--green);
		animation: pulse 1.4s infinite;
		display: inline-block;
	}
	.dot.off {
		background: var(--red);
		animation: none;
	}
	.live-on {
		color: var(--green);
	}
	.live-off {
		color: var(--red);
	}
	.spacer {
		flex: 1;
	}
	.stat {
		font-size: 10px;
		letter-spacing: 1px;
	}
	.stat .k {
		color: var(--text-dim);
	}
	.stat .v {
		color: var(--text);
		font-weight: 600;
	}
	.clock {
		color: var(--text-muted);
		font-size: 11px;
		letter-spacing: 1px;
	}
</style>
