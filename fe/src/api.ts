import type { APIKeyMeta, AuthMeResponse, CreateAPIKeyResponse, SessionMeta, StatResponse, UserRow } from './types';

const apiPrefix = '/api/v1';

async function parseJSON<T>(res: Response): Promise<T | null> {
  const text = await res.text();
  if (!text) {
    return null;
  }
  try {
    return JSON.parse(text) as T;
  } catch {
    return null;
  }
}

export async function fetchAuthMe(): Promise<
  { ok: true; data: AuthMeResponse } | { ok: false; error: string }
> {
  const res = await fetch(`${apiPrefix}/auth/me`, {
    credentials: 'include',
    headers: { Accept: 'application/json' },
  });
  if (!res.ok) {
    const body = await parseJSON<{ error?: string }>(res);
    return { ok: false, error: body?.error ?? `Request failed (${res.status})` };
  }
  const data = await parseJSON<AuthMeResponse>(res);
  if (!data) {
    return { ok: false, error: 'Empty response from server.' };
  }
  return { ok: true, data };
}

export async function fetchStat(): Promise<{ ok: boolean; status: number; data?: StatResponse; error?: string }> {
  const res = await fetch(`${apiPrefix}/stat`, {
    credentials: 'include',
    headers: { Accept: 'application/json' },
  });
  if (res.status === 401) {
    return { ok: false, status: 401, error: 'Sign in to see your files.' };
  }
  if (!res.ok) {
    const body = await parseJSON<{ error?: string }>(res);
    return { ok: false, status: res.status, error: body?.error ?? `Request failed (${res.status})` };
  }
  const data = await parseJSON<StatResponse>(res);
  if (!data) {
    return { ok: false, status: res.status, error: 'Empty response from server.' };
  }
  return { ok: true, status: res.status, data };
}

export async function uploadLuggage(
  file: File,
  ttlMinutes: number,
): Promise<{ ok: true; key: string } | { ok: false; error: string; unauthorized?: boolean }> {
  const fd = new FormData();
  fd.set('file', file, file.name);
  if (Number.isFinite(ttlMinutes) && ttlMinutes > 0) {
    fd.set('ttl', String(Math.floor(ttlMinutes)));
  }
  const res = await fetch(`${apiPrefix}/luggage`, {
    method: 'POST',
    body: fd,
    credentials: 'include',
  });
  if (res.status === 401) {
    return { ok: false, error: 'Session expired or missing. Sign in again.', unauthorized: true };
  }
  if (!res.ok) {
    const body = await parseJSON<{ error?: string }>(res);
    return { ok: false, error: body?.error ?? `Upload failed (${res.status})` };
  }
  const body = await parseJSON<{ key?: string }>(res);
  if (!body?.key) {
    return { ok: false, error: 'Server did not return a key.' };
  }
  return { ok: true, key: body.key };
}

export async function deleteLuggage(
  key: string,
): Promise<{ ok: true } | { ok: false; error: string; unauthorized?: boolean }> {
  const res = await fetch(`${apiPrefix}/luggage/${encodeURIComponent(key)}`, {
    method: 'DELETE',
    credentials: 'include',
  });
  if (res.status === 204) {
    return { ok: true };
  }
  if (res.status === 401) {
    return { ok: false, error: 'Session expired or missing. Sign in again.', unauthorized: true };
  }
  if (res.status === 403) {
    return { ok: false, error: 'You cannot delete this file.' };
  }
  if (res.status === 404) {
    return { ok: false, error: 'File not found.' };
  }
  const body = await parseJSON<{ error?: string }>(res);
  return { ok: false, error: body?.error ?? `Delete failed (${res.status})` };
}

export async function logout(): Promise<{ logoutUrl?: string }> {
  const res = await fetch(`${apiPrefix}/auth/logout`, {
    method: 'POST',
    credentials: 'include',
    headers: { Accept: 'application/json' },
  });
  if (res.status === 200) {
    const body = await parseJSON<{ logoutUrl?: string }>(res);
    return { logoutUrl: body?.logoutUrl };
  }
  return {};
}

export function publicLuggageUrl(key: string): string {
  const path = `${apiPrefix}/luggage/${encodeURIComponent(key)}`;
  return new URL(path, window.location.origin).toString();
}

export async function fetchApiKeys(): Promise<{ ok: boolean; status: number; data?: APIKeyMeta[]; error?: string }> {
  const res = await fetch(`${apiPrefix}/api-keys`, {
    credentials: 'include',
    headers: { Accept: 'application/json' },
  });
  if (res.status === 401) {
    return { ok: false, status: 401, error: 'Sign in required.' };
  }
  if (!res.ok) {
    const body = await parseJSON<{ error?: string }>(res);
    return { ok: false, status: res.status, error: body?.error ?? `Request failed (${res.status})` };
  }
  const data = await parseJSON<APIKeyMeta[]>(res);
  if (!data) {
    return { ok: false, status: res.status, error: 'Empty response from server.' };
  }
  return { ok: true, status: res.status, data };
}

export async function createApiKey(
  label: string,
): Promise<{ ok: true; data: CreateAPIKeyResponse } | { ok: false; error: string; unauthorized?: boolean }> {
  const res = await fetch(`${apiPrefix}/api-keys`, {
    method: 'POST',
    credentials: 'include',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
    body: JSON.stringify({ label: label.trim() || undefined }),
  });
  if (res.status === 401) {
    return { ok: false, error: 'Session expired or missing. Sign in again.', unauthorized: true };
  }
  if (!res.ok) {
    const body = await parseJSON<{ error?: string }>(res);
    return { ok: false, error: body?.error ?? `Create failed (${res.status})` };
  }
  const data = await parseJSON<CreateAPIKeyResponse>(res);
  if (!data?.key) {
    return { ok: false, error: 'Server did not return a key.' };
  }
  return { ok: true, data };
}

export async function fetchSessions(): Promise<{ ok: boolean; status: number; data?: SessionMeta[]; error?: string }> {
  const res = await fetch(`${apiPrefix}/sessions`, {
    credentials: 'include',
    headers: { Accept: 'application/json' },
  });
  if (res.status === 401) {
    return { ok: false, status: 401, error: 'Sign in required.' };
  }
  if (!res.ok) {
    const body = await parseJSON<{ error?: string }>(res);
    return { ok: false, status: res.status, error: body?.error ?? `Request failed (${res.status})` };
  }
  const data = await parseJSON<SessionMeta[]>(res);
  if (!data || !Array.isArray(data)) {
    return { ok: false, status: res.status, error: 'Empty response from server.' };
  }
  return { ok: true, status: res.status, data };
}

export async function revokeSession(
  id: number,
): Promise<{ ok: true } | { ok: false; error: string; unauthorized?: boolean }> {
  const res = await fetch(`${apiPrefix}/sessions/${encodeURIComponent(String(id))}`, {
    method: 'DELETE',
    credentials: 'include',
  });
  if (res.status === 204) {
    return { ok: true };
  }
  if (res.status === 401) {
    return { ok: false, error: 'Session expired or missing. Sign in again.', unauthorized: true };
  }
  if (res.status === 404) {
    return { ok: false, error: 'Session not found.' };
  }
  const body = await parseJSON<{ error?: string }>(res);
  return { ok: false, error: body?.error ?? `Revoke failed (${res.status})` };
}

export async function revokeOtherSessions(): Promise<
  { ok: true } | { ok: false; error: string; unauthorized?: boolean }
> {
  const res = await fetch(`${apiPrefix}/sessions?others=true`, {
    method: 'DELETE',
    credentials: 'include',
  });
  if (res.status === 204) {
    return { ok: true };
  }
  if (res.status === 401) {
    return { ok: false, error: 'Session expired or missing. Sign in again.', unauthorized: true };
  }
  const body = await parseJSON<{ error?: string }>(res);
  return { ok: false, error: body?.error ?? `Revoke failed (${res.status})` };
}

export async function revokeAllSessions(): Promise<
  { ok: true } | { ok: false; error: string; unauthorized?: boolean }
> {
  const res = await fetch(`${apiPrefix}/sessions`, {
    method: 'DELETE',
    credentials: 'include',
  });
  if (res.status === 204) {
    return { ok: true };
  }
  if (res.status === 401) {
    return { ok: false, error: 'Session expired or missing. Sign in again.', unauthorized: true };
  }
  const body = await parseJSON<{ error?: string }>(res);
  return { ok: false, error: body?.error ?? `Revoke failed (${res.status})` };
}

/** Returns users if caller is admin; 403 if not admin. */
export async function fetchAdminUsers(): Promise<
  { ok: true; data: UserRow[] } | { ok: false; status: number; error?: string }
> {
  const res = await fetch(`${apiPrefix}/admin/users`, {
    credentials: 'include',
    headers: { Accept: 'application/json' },
  });
  if (res.status === 200) {
    const data = await parseJSON<UserRow[]>(res);
    if (!data || !Array.isArray(data)) {
      return { ok: false, status: res.status, error: 'Invalid user list response.' };
    }
    return { ok: true, data };
  }
  if (res.status === 403) {
    return { ok: false, status: 403 };
  }
  const body = await parseJSON<{ error?: string }>(res);
  return { ok: false, status: res.status, error: body?.error ?? `Request failed (${res.status})` };
}

export async function patchAdminUser(
  id: number,
  patch: Partial<{
    role: string;
    disabled: boolean;
    maxPoolBytes: number;
    maxSingleFileBytes: number;
    dailyMaxUploads: number;
  }>,
): Promise<{ ok: true } | { ok: false; error: string; unauthorized?: boolean }> {
  const res = await fetch(`${apiPrefix}/admin/users/${encodeURIComponent(String(id))}`, {
    method: 'PATCH',
    credentials: 'include',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
    body: JSON.stringify(patch),
  });
  if (res.status === 204) {
    return { ok: true };
  }
  if (res.status === 401) {
    return { ok: false, error: 'Session expired or missing. Sign in again.', unauthorized: true };
  }
  const body = await parseJSON<{ error?: string }>(res);
  return { ok: false, error: body?.error ?? `Update failed (${res.status})` };
}

export async function deleteApiKey(
  id: number,
): Promise<{ ok: true } | { ok: false; error: string; unauthorized?: boolean }> {
  const res = await fetch(`${apiPrefix}/api-keys/${encodeURIComponent(String(id))}`, {
    method: 'DELETE',
    credentials: 'include',
  });
  if (res.status === 204) {
    return { ok: true };
  }
  if (res.status === 401) {
    return { ok: false, error: 'Session expired or missing. Sign in again.', unauthorized: true };
  }
  if (res.status === 404) {
    return { ok: false, error: 'Key not found.' };
  }
  const body = await parseJSON<{ error?: string }>(res);
  return { ok: false, error: body?.error ?? `Delete failed (${res.status})` };
}
