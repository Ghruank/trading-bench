<script lang="ts">
	import { onDestroy } from 'svelte';
	import Header from '$lib/components/Header.svelte';
	import { clockUTC } from '$lib/format';

	// ── STATE 1: form ──────────────────────────────────────────────────────────
	let contestantId = '';
	let language = 'rust';
	let file: File | null = null;
	let dragging = false;
	let uploading = false;
	let error = '';
	let fileInput: HTMLInputElement;

	const MAX_BYTES = 50 * 1024 * 1024;

	function pickFile(f: File | null | undefined) {
		if (!f) return;
		file = f;
		error = '';
	}
	function onFileChange(e: Event) {
		pickFile((e.target as HTMLInputElement).files?.[0]);
	}
	function onDrop(e: DragEvent) {
		dragging = false;
		pickFile(e.dataTransfer?.files?.[0]);
	}
	function openPicker() {
		fileInput?.click();
	}
	function fileSize(bytes: number): string {
		if (bytes < 1024) return `${bytes} B`;
		if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
		return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
	}

	function validate(): string | null {
		if (!contestantId.trim()) return 'CONTESTANT ID IS REQUIRED';
		if (!file) return 'SELECT A .ZIP ARCHIVE';
		if (!file.name.toLowerCase().endsWith('.zip')) return 'FILE MUST BE A .ZIP ARCHIVE';
		if (file.size > MAX_BYTES) return 'FILE EXCEEDS THE 50MB LIMIT';
		return null;
	}

	async function submit() {
		const v = validate();
		if (v) {
			error = v;
			return;
		}
		error = '';
		uploading = true;
		try {
			const fd = new FormData();
			fd.append('file', file!);
			fd.append('language', language);
			fd.append('contestant_id', contestantId.trim());

			const res = await fetch('/api/v1/submit', { method: 'POST', body: fd });
			if (!res.ok) {
				const b = await res.json().catch(() => ({}));
				error = String(b.error ?? `UPLOAD FAILED (${res.status})`).toUpperCase();
				uploading = false;
				return;
			}
			const data = await res.json();
			startTracking(data.submission_id);
		} catch {
			error = 'CONNECTION FAILED — IS THE PLATFORM RUNNING?';
			uploading = false;
		}
	}

	// ── STATE 2: tracking ──────────────────────────────────────────────────────
	let submissionId: string | null = null;
	let status = '';
	let message = '';
	let stamps: Record<string, string> = {};
	let pollTimer: ReturnType<typeof setInterval> | null = null;

	// The submission status machine. `scoring` is a presentational stage — the
	// backend keeps a submission `running` through the benchmark+scoring window
	// and flips straight to `completed`, so SCORING lights up as done on finish.
	const STAGES = [
		{ key: 'queued', label: 'QUEUED' },
		{ key: 'building', label: 'BUILDING' },
		{ key: 'starting', label: 'STARTING' },
		{ key: 'running', label: 'RUNNING' },
		{ key: 'scoring', label: 'SCORING' },
		{ key: 'completed', label: 'COMPLETED' }
	];

	$: curIdx = STAGES.findIndex((s) => s.key === status);
	$: isComplete = status === 'completed';
	$: isFailed = status === 'failed';

	$: steps = STAGES.map((s, i) => {
		let state: 'done' | 'current' | 'pending';
		if (isComplete) state = 'done';
		else if (isFailed) state = stamps[s.key] ? 'done' : 'pending';
		else if (curIdx === -1) state = 'pending';
		else if (i < curIdx) state = 'done';
		else if (i === curIdx) state = 'current';
		else state = 'pending';
		return { label: s.label, state, ts: stamps[s.key] ?? '—' };
	});

	function startTracking(id: string) {
		submissionId = id;
		status = 'queued';
		message = '';
		stamps = { queued: clockUTC() };
		uploading = false;
		poll();
		pollTimer = setInterval(poll, 2000);
	}

	function stopPolling() {
		if (pollTimer) clearInterval(pollTimer);
		pollTimer = null;
	}

	async function poll() {
		if (!submissionId) return;
		try {
			const res = await fetch(`/api/v1/submit/${submissionId}/status`);
			// 404 = status record not yet in Redis; keep the optimistic 'queued'.
			if (res.status === 404 || !res.ok) return;
			const s = await res.json();
			status = s.status ?? status;
			message = s.message ?? '';

			if (!isFailed) {
				const idx = STAGES.findIndex((x) => x.key === status);
				for (let i = 0; i <= idx; i++) {
					const k = STAGES[i].key;
					if (!stamps[k]) stamps[k] = clockUTC();
				}
				stamps = stamps; // nudge reactivity
			}
			if (status === 'completed' || status === 'failed') stopPolling();
		} catch {
			/* transient; next tick retries */
		}
	}

	function reset() {
		stopPolling();
		submissionId = null;
		status = '';
		message = '';
		stamps = {};
		error = '';
		file = null;
		uploading = false;
	}

	onDestroy(stopPolling);
</script>

<div class="app">
	<Header />

	<div class="page">
		<a class="back" href="/">← LEADERBOARD</a>

		<div class="panel">
			{#if submissionId === null}
				<!-- ── STATE 1: SUBMISSION FORM ─────────────────────────────────── -->
				<div class="panel-header"><span>SUBMIT TRADING ENGINE</span></div>

				<form class="form" on:submit|preventDefault={submit}>
					<label class="field">
						<span class="label">CONTESTANT ID</span>
						<input
							type="text"
							bind:value={contestantId}
							placeholder="team-alpha"
							autocomplete="off"
							spellcheck="false"
							disabled={uploading}
						/>
					</label>

					<label class="field">
						<span class="label">LANGUAGE</span>
						<select bind:value={language} disabled={uploading}>
							<option value="rust">RUST</option>
							<option value="go">GO</option>
							<option value="cpp">C++</option>
							<option value="binary">BINARY</option>
						</select>
					</label>

					<div class="field">
						<span class="label">SOURCE ARCHIVE</span>
						<div
							class="dropzone"
							class:drag={dragging}
							class:has-file={!!file}
							role="button"
							tabindex="0"
							on:click={openPicker}
							on:keydown={(e) => (e.key === 'Enter' || e.key === ' ') && openPicker()}
							on:dragover|preventDefault={() => (dragging = true)}
							on:dragleave|preventDefault={() => (dragging = false)}
							on:drop|preventDefault={onDrop}
						>
							{#if file}
								<span class="fname">{file.name}</span>
								<span class="fsize">{fileSize(file.size)}</span>
							{:else}
								DROP ZIP FILE HERE OR CLICK TO BROWSE
							{/if}
						</div>
						<input
							type="file"
							accept=".zip"
							bind:this={fileInput}
							on:change={onFileChange}
							hidden
						/>
					</div>

					{#if error}
						<div class="error">▲ {error}</div>
					{/if}

					<button class="submit" type="submit" disabled={uploading}>
						{uploading ? '[ UPLOADING... ]' : '[ SUBMIT FOR BENCHMARKING ]'}
					</button>
				</form>
			{:else}
				<!-- ── STATE 2: SUBMISSION TRACKING ─────────────────────────────── -->
				<div class="panel-header">
					<span>SUBMISSION TRACKING</span>
					{#if isComplete}
						<span class="ph-done">COMPLETE</span>
					{:else if isFailed}
						<span class="ph-fail">FAILED</span>
					{:else}
						<span class="ph-live">LIVE</span>
					{/if}
				</div>

				<div class="track">
					<div class="subid">
						<span class="subid-k">SUBMISSION ID</span>
						<span class="subid-v">{submissionId}</span>
					</div>

					<div class="timeline">
						{#each steps as step}
							<div class="step {step.state}">
								<span class="marker">{step.state === 'pending' ? '○' : '●'}</span>
								<span class="step-label">{step.label}</span>
								<span class="step-ts">{step.ts}</span>
								<span class="step-tag">
									{#if step.state === 'done'}✓
									{:else if step.state === 'current'}← current
									{:else}—{/if}
								</span>
							</div>
						{/each}
					</div>

					{#if isFailed}
						<div class="error block">▲ {message || 'SUBMISSION FAILED'}</div>
						<button class="submit" on:click={reset}>[ SUBMIT ANOTHER → ]</button>
					{:else if isComplete}
						<div class="done-msg">BENCHMARK COMPLETE</div>
						<div class="links">
							<a class="link-amber" href={`/submission/${submissionId}`}>VIEW YOUR RESULTS →</a>
							<a class="link-dim" href="/">VIEW LEADERBOARD →</a>
						</div>
					{:else}
						<p class="note">
							Your submission is being benchmarked. Results will appear on the leaderboard
							automatically.
						</p>
						<a class="link-amber" href="/">VIEW LEADERBOARD →</a>
					{/if}
				</div>
			{/if}
		</div>
	</div>
</div>

<style>
	.page {
		flex: 1;
		overflow-y: auto;
		padding: 16px 18px 40px;
	}
	.back {
		display: inline-block;
		color: var(--text-muted);
		font-size: 11px;
		letter-spacing: 1px;
		margin-bottom: 16px;
	}
	.back:hover {
		color: var(--amber);
	}

	.panel {
		max-width: 560px;
		margin: 0 auto;
		background: var(--bg-panel);
		border: 1px solid var(--border);
	}

	/* ── form ──────────────────────────────────────────────────────────────── */
	.form,
	.track {
		padding: 22px 20px;
		display: flex;
		flex-direction: column;
		gap: 18px;
	}
	.field {
		display: flex;
		flex-direction: column;
		gap: 6px;
	}
	.label {
		color: var(--text-muted);
		font-size: 10px;
		letter-spacing: 1.5px;
	}

	input,
	select {
		background: #111;
		border: 1px solid #333;
		color: #e2e2e2;
		font-family: 'IBM Plex Mono', monospace;
		font-size: 12px;
		padding: 8px 10px;
		border-radius: 0;
		width: 100%;
	}
	input:focus,
	select:focus {
		outline: none;
		border-color: #ffb000;
	}
	input:disabled,
	select:disabled {
		opacity: 0.5;
	}

	.dropzone {
		border: 1px dashed #333;
		background: #0a0a0a;
		padding: 40px;
		text-align: center;
		color: #555;
		cursor: pointer;
		transition: border-color 0.1s, color 0.1s;
		font-size: 12px;
		letter-spacing: 1px;
	}
	.dropzone.drag {
		border-color: #ffb000;
		color: #e2e2e2;
	}
	.dropzone.has-file {
		border-color: #333;
		color: var(--amber);
		display: flex;
		flex-direction: column;
		gap: 4px;
		padding: 22px;
	}
	.dropzone .fname {
		color: var(--amber);
		font-weight: 600;
		word-break: break-all;
	}
	.dropzone .fsize {
		color: var(--text-muted);
		font-size: 10px;
	}

	.submit {
		background: var(--amber);
		color: #0a0a0a;
		border: none;
		font-family: 'IBM Plex Mono', monospace;
		font-size: 12px;
		font-weight: 600;
		letter-spacing: 1px;
		padding: 11px;
		cursor: pointer;
		width: 100%;
	}
	.submit:hover {
		background: #ffc23a;
	}
	.submit:disabled {
		opacity: 0.6;
		cursor: default;
	}

	.error {
		color: var(--red);
		font-size: 11px;
		letter-spacing: 0.5px;
	}
	.error.block {
		border: 1px solid rgba(255, 68, 68, 0.3);
		padding: 10px;
		word-break: break-word;
	}

	/* ── tracking ──────────────────────────────────────────────────────────── */
	.subid {
		display: flex;
		flex-direction: column;
		gap: 4px;
		border-bottom: 1px solid var(--border);
		padding-bottom: 16px;
	}
	.subid-k {
		color: var(--text-muted);
		font-size: 10px;
		letter-spacing: 1.5px;
	}
	.subid-v {
		color: var(--amber);
		font-size: 13px;
		font-weight: 600;
		word-break: break-all;
	}

	.timeline {
		position: relative;
		display: flex;
		flex-direction: column;
		gap: 2px;
	}
	/* connecting pipeline line behind the markers */
	.timeline::before {
		content: '';
		position: absolute;
		left: 5px;
		top: 12px;
		bottom: 12px;
		width: 1px;
		background: var(--border);
	}
	.step {
		display: grid;
		grid-template-columns: 16px 1fr auto auto;
		align-items: center;
		gap: 10px;
		padding: 5px 0;
		font-size: 12px;
	}
	.marker {
		position: relative;
		z-index: 1;
		font-size: 11px;
		line-height: 1;
		text-align: center;
	}
	.step.pending .marker,
	.step.pending .step-label,
	.step.pending .step-tag,
	.step.pending .step-ts {
		color: var(--text-dim);
	}
	.step.done .marker {
		color: var(--green);
	}
	.step.done .step-label {
		color: var(--text);
	}
	.step.done .step-tag {
		color: var(--green);
	}
	.step.current .marker {
		color: var(--amber);
		animation: pulse 1.4s infinite;
	}
	.step.current .step-label {
		color: var(--amber);
		font-weight: 600;
	}
	.step.current .step-tag {
		color: var(--amber);
	}
	.step-ts {
		color: var(--text-muted);
		font-size: 11px;
		letter-spacing: 0.5px;
	}
	.step-tag {
		font-size: 10px;
		letter-spacing: 1px;
		min-width: 56px;
		text-align: right;
	}

	.note {
		color: var(--text-muted);
		font-size: 11px;
		line-height: 1.6;
		margin: 0;
	}
	.done-msg {
		color: var(--green);
		font-size: 13px;
		font-weight: 600;
		letter-spacing: 1.5px;
	}
	.links {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}
	.link-amber {
		color: var(--amber);
		font-size: 12px;
		letter-spacing: 1px;
	}
	.link-amber:hover {
		text-decoration: underline;
	}
	.link-dim {
		color: var(--text-muted);
		font-size: 12px;
		letter-spacing: 1px;
	}
	.link-dim:hover {
		color: var(--amber);
	}

	/* panel-header status pills */
	.ph-live {
		color: var(--blue);
	}
	.ph-done {
		color: var(--green);
	}
	.ph-fail {
		color: var(--red);
	}
</style>
