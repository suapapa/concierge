export type KeyStat = {
  key: string;
  filename: string;
  mimeType: string;
  ownerUserId: number;
  activeRefs: number;
  fileSize: number;
  directory: string;
  /** RFC3339Nano UTC from server; omitted for objects uploaded before sidecar stored `expiresAt`. */
  expiresAt?: string;
};

export type StatResponse = {
  totalKeys: number;
  totalSize: number;
  activeRefs: Record<string, number>;
  keys: KeyStat[];
};

export type AuthUser = {
  id: number;
  email: string;
  displayName?: string;
  pictureUrl?: string;
  role: string;
};

export type AuthMeResponse = {
  authenticated: boolean;
  providerName?: string;
  loginUrl: string;
  authMethod?: string;
  user?: AuthUser;
};

export type SessionMeta = {
  id: number;
  createdAt: string;
  lastUsedAt: string;
  expiresAt: string;
  absoluteExpiresAt: string;
  userAgent?: string;
  ipAddress?: string;
  current: boolean;
};

export type APIKeyMeta = {
  id: number;
  prefix: string;
  label?: string;
  createdAt: string;
  lastUsedAt?: string | null;
};

export type CreateAPIKeyResponse = {
  id: number;
  key: string;
  prefix: string;
  label?: string;
  createdAt: string;
};

/** User row from GET /admin/users (includes per-user quotas and disabled status). */
export type UserRow = {
  id: number;
  oidcIssuer: string;
  oidcSubject: string;
  email: string;
  displayName?: string;
  pictureUrl?: string;
  role: string;
  disabled: boolean;
  maxPoolBytes: number;
  maxSingleFileBytes: number;
  dailyMaxUploads: number;
};
