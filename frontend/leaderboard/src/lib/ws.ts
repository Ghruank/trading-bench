import { browser } from '$app/environment';
import { PUBLIC_WS_URL } from '$env/static/public';
import {
	connected,
	setLeaderboard,
	mergeEntry,
	pushEvent,
	type LeaderboardEntry,
	type StatusUpdate
} from './stores/leaderboard';

// Exponential backoff schedule, capped at 30s; index resets on a clean connect.
const BACKOFF = [1000, 2000, 4000, 8000, 16000, 30000];

/**
 * Opens the leaderboard WebSocket and keeps it alive with auto-reconnect.
 * Returns a teardown function (call from onDestroy).
 *
 * Frame protocol (matches leaderboard-api):
 *   { "type": "leaderboard",    "data": LeaderboardEntry[] }   → replace store
 *   { "type": "status_update",  submission_id, status, message } → prepend feed
 * Also tolerates the generic { "type": "snapshot" } / { "type": "update" } shapes.
 */
export function connectWS(): () => void {
	if (!browser) return () => {};

	let ws: WebSocket | null = null;
	let attempt = 0;
	let reconnectTimer: ReturnType<typeof setTimeout> | null = null;
	let closed = false;

	const open = () => {
		ws = new WebSocket(PUBLIC_WS_URL);

		ws.onopen = () => {
			attempt = 0; // reset backoff on a successful connect
			connected.set(true);
			// The server pushes a snapshot on connect; this request is a harmless
			// no-op for servers that expect one.
			try {
				ws?.send(JSON.stringify({ type: 'snapshot_request' }));
			} catch {
				/* ignore */
			}
		};

		ws.onmessage = (ev) => handleMessage(ev.data);

		ws.onclose = () => {
			connected.set(false);
			scheduleReconnect();
		};

		ws.onerror = () => {
			connected.set(false);
			ws?.close();
		};
	};

	const scheduleReconnect = () => {
		if (closed) return;
		const delay = BACKOFF[Math.min(attempt, BACKOFF.length - 1)];
		attempt += 1;
		reconnectTimer = setTimeout(open, delay);
	};

	open();

	return () => {
		closed = true;
		if (reconnectTimer) clearTimeout(reconnectTimer);
		ws?.close();
	};
}

function handleMessage(raw: unknown): void {
	if (typeof raw !== 'string') return;
	let msg: Record<string, unknown>;
	try {
		msg = JSON.parse(raw);
	} catch {
		return;
	}

	switch (msg.type) {
		case 'leaderboard':
		case 'snapshot':
			setLeaderboard((msg.data as LeaderboardEntry[]) ?? []);
			break;
		case 'update':
			if (msg.data) mergeEntry(msg.data as LeaderboardEntry);
			break;
		case 'status_update':
			pushEvent({
				type: 'status_update',
				submission_id: String(msg.submission_id ?? ''),
				status: String(msg.status ?? ''),
				message: String(msg.message ?? ''),
				timestamp: new Date().toISOString()
			} satisfies StatusUpdate);
			break;
	}
}
