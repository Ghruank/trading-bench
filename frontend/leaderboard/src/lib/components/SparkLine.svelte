<script lang="ts">
	import { onMount, onDestroy } from 'svelte';

	export let label = '';
	export let active = false;
	/** Center (ms) the random walk gravitates toward; real data via addPoint(). */
	export let baseline = 50;

	const N = 120; // 60s @ 500ms
	const buf: number[] = new Array(N).fill(0);

	// Canvas literals (mirror the CSS design tokens; canvas can't read CSS vars).
	const C = {
		bg: '#0a0a0a',
		amber: '#FFB000',
		grid: '#1e1e1e',
		dim: '#3a3a3a'
	};

	let canvas: HTMLCanvasElement;
	let ctx: CanvasRenderingContext2D | null = null;
	let cssW = 0;
	let cssH = 0;
	let timer: ReturnType<typeof setInterval>;
	let ro: ResizeObserver;

	/** Push a real datapoint (ms). */
	export function addPoint(v: number): void {
		buf.shift();
		buf.push(Math.max(0, v));
	}

	function tick() {
		if (active) {
			const prev = buf[N - 1] || baseline;
			// Mean-reverting random walk around the baseline.
			const drift = (baseline - prev) * 0.05;
			const noise = (Math.random() - 0.5) * baseline * 0.25;
			addPoint(Math.max(1, prev + drift + noise));
		}
		draw();
	}

	function resize() {
		if (!canvas) return;
		const dpr = window.devicePixelRatio || 1;
		cssW = canvas.clientWidth;
		cssH = canvas.clientHeight;
		canvas.width = Math.max(1, Math.floor(cssW * dpr));
		canvas.height = Math.max(1, Math.floor(cssH * dpr));
		ctx = canvas.getContext('2d');
		ctx?.setTransform(dpr, 0, 0, dpr, 0, 0);
		draw();
	}

	function draw() {
		if (!ctx || cssW === 0) return;
		ctx.clearRect(0, 0, cssW, cssH);
		ctx.fillStyle = C.bg;
		ctx.fillRect(0, 0, cssW, cssH);

		if (!active) {
			ctx.fillStyle = C.dim;
			ctx.font = "11px 'IBM Plex Mono', monospace";
			ctx.textAlign = 'center';
			ctx.textBaseline = 'middle';
			ctx.fillText('NO ACTIVE RUN', cssW / 2, cssH / 2);
			return;
		}

		const padL = 4;
		const padR = 4;
		const padT = 16;
		const padB = 14;
		const w = cssW - padL - padR;
		const h = cssH - padT - padB;

		const maxV = Math.max(100, ...buf) * 1.1;

		// Horizontal gridlines + ms labels.
		ctx.textAlign = 'left';
		ctx.textBaseline = 'bottom';
		ctx.font = "9px 'IBM Plex Mono', monospace";
		for (let g = 0; g <= 2; g++) {
			const frac = g / 2;
			const y = padT + h * frac;
			ctx.strokeStyle = C.grid;
			ctx.lineWidth = 0.5;
			ctx.beginPath();
			ctx.moveTo(padL, y);
			ctx.lineTo(cssW - padR, y);
			ctx.stroke();
			const val = Math.round(maxV * (1 - frac));
			ctx.fillStyle = C.dim;
			ctx.fillText(`${val}ms`, padL + 2, y - 1);
		}

		// Latency line.
		ctx.strokeStyle = C.amber;
		ctx.lineWidth = 1.5;
		ctx.beginPath();
		for (let i = 0; i < N; i++) {
			const x = padL + (i / (N - 1)) * w;
			const y = padT + h * (1 - Math.min(1, buf[i] / maxV));
			if (i === 0) ctx.moveTo(x, y);
			else ctx.lineTo(x, y);
		}
		ctx.stroke();

		// Current-value dot at the right edge.
		const last = buf[N - 1];
		const lx = padL + w;
		const ly = padT + h * (1 - Math.min(1, last / maxV));
		ctx.fillStyle = C.amber;
		ctx.beginPath();
		ctx.arc(lx, ly, 4, 0, Math.PI * 2);
		ctx.fill();
	}

	onMount(() => {
		resize();
		ro = new ResizeObserver(resize);
		ro.observe(canvas);
		timer = setInterval(tick, 500);
	});
	onDestroy(() => {
		clearInterval(timer);
		ro?.disconnect();
	});

	// Redraw when label/active change (referenced so Svelte tracks them).
	$: {
		label;
		active;
		if (ctx) draw();
	}
</script>

<div class="spark">
	<div class="title">
		P99 LATENCY — {active ? label || 'ACTIVE' : 'NO ACTIVE RUN'} — LAST 60s
	</div>
	<canvas bind:this={canvas}></canvas>
</div>

<style>
	.spark {
		height: 140px;
		min-height: 140px;
		flex-shrink: 0; /* never let the table above squeeze the sparkline out */
		border-top: 1px solid var(--border);
		background: var(--bg);
		display: flex;
		flex-direction: column;
	}
	.title {
		font-size: 9px;
		color: var(--text-dim);
		letter-spacing: 1px;
		padding: 3px 8px 0;
	}
	canvas {
		flex: 1;
		width: 100%;
		display: block;
	}
</style>
