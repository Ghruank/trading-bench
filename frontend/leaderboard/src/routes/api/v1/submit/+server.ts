import { env } from '$env/dynamic/private';
import type { RequestHandler } from './$types';

// Same-origin proxy to upload-api. The browser POSTs multipart form-data here
// (no CORS, since it's same-origin); this server-side handler forwards it to
// upload-api, which lives on a different host/port and sets no CORS headers.
// Configure the target with UPLOAD_API_URL (defaults to local dev).
const UPLOAD_API = env.UPLOAD_API_URL ?? 'http://localhost:8081';

export const POST: RequestHandler = async ({ request }) => {
	// Re-encode the parsed form so undici sets a fresh multipart boundary.
	const incoming = await request.formData();
	const forwarded = new FormData();
	for (const [key, value] of incoming) {
		forwarded.append(key, value);
	}

	let res: Response;
	try {
		res = await fetch(`${UPLOAD_API}/api/v1/submit`, { method: 'POST', body: forwarded });
	} catch {
		return new Response(JSON.stringify({ error: 'upload-api unreachable' }), {
			status: 502,
			headers: { 'content-type': 'application/json' }
		});
	}

	const body = await res.text();
	return new Response(body, {
		status: res.status,
		headers: { 'content-type': res.headers.get('content-type') ?? 'application/json' }
	});
};
