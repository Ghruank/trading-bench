<script lang="ts">
	import '../app.css';
	import { onMount, onDestroy } from 'svelte';
	import { PUBLIC_API_URL } from '$env/static/public';
	import { setLeaderboard } from '$lib/stores/leaderboard';
	import { connectWS } from '$lib/ws';

	// The WebSocket lives in the root layout, which persists across client-side
	// navigation — so moving from / to /submission/[id] keeps the connection
	// (and the `connected` store) alive. Both pages read the shared stores.
	let disconnect: () => void = () => {};

	onMount(() => {
		// Seed the leaderboard over REST; the WS snapshot then keeps it live.
		fetch(`${PUBLIC_API_URL}/api/v1/leaderboard`)
			.then((r) => (r.ok ? r.json() : []))
			.then((data) => setLeaderboard(data))
			.catch(() => {});
		disconnect = connectWS();
	});
	onDestroy(() => disconnect());
</script>

<slot />
