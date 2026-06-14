<script lang="ts">
	import { onMount, onDestroy } from 'svelte';
	import * as d3 from 'd3';

	// Latencies in milliseconds.
	export let p50 = 0;
	export let p90 = 0;
	export let p99 = 0;

	const HEIGHT = 180;
	const MARGIN = { top: 16, right: 18, bottom: 34, left: 52 };

	// Canvas/design literals.
	const C = {
		amber: '#FFB000',
		border: '#1e1e1e',
		muted: '#666666'
	};

	let host: HTMLDivElement;
	let svgEl: SVGSVGElement;
	let width = 0;
	let ro: ResizeObserver;

	// Classic HDR x-axis: percentile mapped to 1/(1-p) so the tail spreads out
	// on a log scale. p50→2, p90→10, p99→100.
	const tail = (p: number) => 1 / (1 - p / 100);

	function render() {
		if (!svgEl || width === 0) return;

		const points = [
			{ label: 'p50', x: tail(50), y: p50 },
			{ label: 'p90', x: tail(90), y: p90 },
			{ label: 'p99', x: tail(99), y: p99 }
		];

		const innerW = width - MARGIN.left - MARGIN.right;
		const innerH = HEIGHT - MARGIN.top - MARGIN.bottom;

		const x = d3.scaleLog().domain([2, 100]).range([0, innerW]);
		const yMax = Math.max(p99, 1) * 1.15;
		const y = d3.scaleLinear().domain([0, yMax]).range([innerH, 0]).nice();

		const svg = d3.select(svgEl);
		svg.selectAll('*').remove(); // full redraw — no leftover default styling
		svg.attr('width', width).attr('height', HEIGHT);

		const g = svg.append('g').attr('transform', `translate(${MARGIN.left},${MARGIN.top})`);

		// Horizontal gridlines.
		g.append('g')
			.selectAll('line')
			.data(y.ticks(4))
			.join('line')
			.attr('x1', 0)
			.attr('x2', innerW)
			.attr('y1', (d) => y(d))
			.attr('y2', (d) => y(d))
			.attr('stroke', C.border)
			.attr('stroke-width', 0.5);

		// Axes (custom-styled; D3 defaults stripped).
		const xAxis = g
			.append('g')
			.attr('transform', `translate(0,${innerH})`)
			.call(
				d3
					.axisBottom(x)
					.tickValues(points.map((p) => p.x))
					.tickFormat((_, i) => points[i].label)
			);
		const yAxis = g.append('g').call(d3.axisLeft(y).ticks(4).tickFormat((d) => `${d}`));

		for (const axis of [xAxis, yAxis]) {
			axis.selectAll('path').attr('stroke', C.border).attr('stroke-width', 1);
			axis.selectAll('line').attr('stroke', C.border).attr('stroke-width', 1);
			axis
				.selectAll('text')
				.attr('fill', C.muted)
				.attr('font-size', '10px')
				.attr('font-family', "'IBM Plex Mono', monospace");
		}

		// Curve through the percentile points.
		const line = d3
			.line<{ x: number; y: number }>()
			.x((d) => x(d.x))
			.y((d) => y(d.y))
			.curve(d3.curveMonotoneX);

		g.append('path')
			.datum(points)
			.attr('fill', 'none')
			.attr('stroke', C.amber)
			.attr('stroke-width', 2)
			.attr('d', line);

		// Data point dots.
		g.append('g')
			.selectAll('circle')
			.data(points)
			.join('circle')
			.attr('cx', (d) => x(d.x))
			.attr('cy', (d) => y(d.y))
			.attr('r', 5)
			.attr('fill', C.amber);

		// Axis titles.
		g.append('text')
			.attr('x', innerW / 2)
			.attr('y', innerH + 30)
			.attr('text-anchor', 'middle')
			.attr('fill', C.muted)
			.attr('font-size', '10px')
			.attr('font-family', "'IBM Plex Mono', monospace")
			.attr('letter-spacing', '1px')
			.text('PERCENTILE');

		g.append('text')
			.attr('transform', 'rotate(-90)')
			.attr('x', -innerH / 2)
			.attr('y', -MARGIN.left + 12)
			.attr('text-anchor', 'middle')
			.attr('fill', C.muted)
			.attr('font-size', '10px')
			.attr('font-family', "'IBM Plex Mono', monospace")
			.attr('letter-spacing', '1px')
			.text('LATENCY (ms)');
	}

	onMount(() => {
		width = host.clientWidth;
		ro = new ResizeObserver(() => {
			width = host.clientWidth;
			render();
		});
		ro.observe(host);
		render();
	});
	onDestroy(() => ro?.disconnect());

	// Re-render when inputs change.
	$: {
		p50;
		p90;
		p99;
		render();
	}
</script>

<div class="histo" bind:this={host}>
	<svg bind:this={svgEl}></svg>
</div>

<style>
	.histo {
		width: 100%;
		background: var(--bg);
	}
	svg {
		display: block;
	}
</style>
