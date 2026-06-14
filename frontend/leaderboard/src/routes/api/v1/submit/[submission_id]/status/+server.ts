import { env } from '$env/dynamic/private';
import type { RequestHandler } from './$types';

// Same-origin proxy to upload-api's status endpoint (see ../+server.ts).
const UPLOAD_API = env.UPLOAD_API_URL ?? 'http://localhost:8081';

export const GET: RequestHandler = async ({ params }) => {
	let res: Response;
	try {
		res = await fetch(`${UPLOAD_API}/api/v1/submit/${params.submission_id}/status`);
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
