import { writable, derived, type Writable, type Readable } from 'svelte/store';

// ── Wire types ─────────────────────────────────────────────────────────────────

export interface LeaderboardEntry {
	rank: number;
	submission_id: string;
	contestant_id: string;
	composite_score: number;
	latency_score: number;
	tps_score: number;
	correctness_ratio: number;
	p99_ns: number;
	tps_achieved: number;
	status: string;
}

export interface StatusUpdate {
	type: 'status_update';
	submission_id: string;
	status: string;
	message: string;
	timestamp: string;
}

export interface ProfileResult {
	p50_ns: number;
	p90_ns: number;
	p99_ns: number;
	tps: number;
}

export interface SubmissionDetail {
	submission_id: string;
	contestant_id: string;
	status: string;
	score_breakdown: Record<string, string>;
	// The backend returns correctness:{id} as a JSON object with numeric values
	// (or null), not the string map the original spec assumed — typed loosely.
	correctness_detail: Record<string, number | string> | null;
	profile_results: Record<string, ProfileResult>;
}

// ── Stores ─────────────────────────────────────────────────────────────────────

/** Current leaderboard, as received from the API/WS (already score-sorted). */
export const leaderboard: Writable<LeaderboardEntry[]> = writable([]);

/** Last 50 status_update events, newest first. */
export const eventFeed: Writable<StatusUpdate[]> = writable([]);

/** WebSocket connection state. */
export const connected: Writable<boolean> = writable(false);

/** First entry currently running — drives the sparkline title. */
export const activeRun: Readable<LeaderboardEntry | null> = derived(
	leaderboard,
	($lb) => $lb.find((e) => e.status === 'running') ?? null
);

// ── Mutations ──────────────────────────────────────────────────────────────────

const MAX_EVENTS = 50;

/** Replace the whole leaderboard, kept sorted by composite score desc. */
export function setLeaderboard(entries: LeaderboardEntry[]): void {
	leaderboard.set(sortByScore(entries));
}

/** Merge a single updated entry (insert or replace), re-sorting in place. */
export function mergeEntry(entry: LeaderboardEntry): void {
	leaderboard.update((list) => {
		const next = list.filter((e) => e.submission_id !== entry.submission_id);
		next.push(entry);
		return sortByScore(next);
	});
}

/** Prepend a status update, capping the feed at MAX_EVENTS. */
export function pushEvent(ev: StatusUpdate): void {
	eventFeed.update((list) => [ev, ...list].slice(0, MAX_EVENTS));
}

function sortByScore(entries: LeaderboardEntry[]): LeaderboardEntry[] {
	return [...entries].sort((a, b) => b.composite_score - a.composite_score);
}
