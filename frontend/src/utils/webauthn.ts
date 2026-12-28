import { getLocale, translate } from '../i18n'

function base64UrlToBuffer(value: string): ArrayBuffer {
  const padded = value.replace(/-/g, '+').replace(/_/g, '/')
  const padLen = (4 - (padded.length % 4)) % 4
  const base64 = padded + '='.repeat(padLen)
  const raw = atob(base64)
  const bytes = new Uint8Array(raw.length)
  for (let i = 0; i < raw.length; i++) {
    bytes[i] = raw.charCodeAt(i)
  }
  return bytes.buffer
}

function bufferToBase64Url(buf: ArrayBuffer | null | undefined): string {
  if (!buf) return ''
  const bytes = new Uint8Array(buf)
  let binary = ''
  for (let i = 0; i < bytes.byteLength; i++) {
    binary += String.fromCharCode(bytes[i])
  }
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/g, '')
}

export function isWebAuthnSupported(): boolean {
  return typeof window !== 'undefined' && typeof window.PublicKeyCredential !== 'undefined' && Boolean(navigator.credentials)
}

interface RawCredentialDescriptor {
  id: string
  type: string
  transports?: string[]
}

function decodeCredentials(list: RawCredentialDescriptor[] | undefined) {
  return Array.isArray(list)
    ? list.map((c) => ({ ...c, id: base64UrlToBuffer(c.id) }))
    : undefined
}

async function postWebAuthn<T>(url: string, fallbackErr: string, body?: unknown): Promise<T> {
  const res = await fetch(url, {
    method: 'POST',
    credentials: 'include',
    ...(body !== undefined
      ? { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }
      : {}),
  })
  if (!res.ok) {
    const err = await res.json().catch(() => ({}))
    throw new Error(err.message || err.error || fallbackErr)
  }
  return res.json().catch(() => ({} as T))
}

export async function registerPasskey(label: string): Promise<void> {
  const { challenge_id, options } = await postWebAuthn<{ challenge_id: string; options: { publicKey: PublicKeyCredentialCreationOptions & { challenge: unknown; user: { id: unknown }; excludeCredentials?: unknown } } }>(
    '/api/auth/passkey/register/begin',
    translate(getLocale(), 'adminAuth.passkeyRegisterStartError'),
  )
  const pubKey = options.publicKey

  pubKey.challenge = base64UrlToBuffer(pubKey.challenge as unknown as string)
  pubKey.user.id = base64UrlToBuffer(pubKey.user.id as unknown as string)
  if (Array.isArray(pubKey.excludeCredentials)) {
    pubKey.excludeCredentials = decodeCredentials(pubKey.excludeCredentials as unknown as RawCredentialDescriptor[]) as unknown as PublicKeyCredentialDescriptor[]
  }

  const credential = (await navigator.credentials.create({ publicKey: pubKey })) as PublicKeyCredential | null
  if (!credential) {
    throw new Error(translate(getLocale(), 'adminAuth.passkeyRegisterCancelled'))
  }
  const resp = credential.response as AuthenticatorAttestationResponse
  const payload = {
    id: credential.id,
    rawId: bufferToBase64Url(credential.rawId),
    type: credential.type,
    response: {
      attestationObject: bufferToBase64Url(resp.attestationObject),
      clientDataJSON: bufferToBase64Url(resp.clientDataJSON),
      transports: typeof resp.getTransports === 'function' ? resp.getTransports() : [],
    },
  }

  await postWebAuthn<void>(
    `/api/auth/passkey/register/finish?challenge_id=${encodeURIComponent(challenge_id)}&label=${encodeURIComponent(label)}`,
    translate(getLocale(), 'adminAuth.passkeyRegisterFinishError'),
    payload,
  )
}

export async function loginWithPasskey(): Promise<void> {
  const { challenge_id, options } = await postWebAuthn<{ challenge_id: string; options: { publicKey: PublicKeyCredentialRequestOptions & { challenge: unknown; allowCredentials?: unknown } } }>(
    '/api/auth/passkey/login/begin',
    translate(getLocale(), 'auth.passkeyLoginStartError'),
  )
  const pubKey = options.publicKey

  pubKey.challenge = base64UrlToBuffer(pubKey.challenge as unknown as string)
  if (Array.isArray(pubKey.allowCredentials)) {
    pubKey.allowCredentials = decodeCredentials(pubKey.allowCredentials as unknown as RawCredentialDescriptor[]) as unknown as PublicKeyCredentialDescriptor[]
  }

  const assertion = (await navigator.credentials.get({ publicKey: pubKey })) as PublicKeyCredential | null
  if (!assertion) {
    throw new Error(translate(getLocale(), 'auth.passkeyLoginCancelled'))
  }
  const resp = assertion.response as AuthenticatorAssertionResponse
  const payload = {
    id: assertion.id,
    rawId: bufferToBase64Url(assertion.rawId),
    type: assertion.type,
    response: {
      authenticatorData: bufferToBase64Url(resp.authenticatorData),
      clientDataJSON: bufferToBase64Url(resp.clientDataJSON),
      signature: bufferToBase64Url(resp.signature),
      userHandle: resp.userHandle ? bufferToBase64Url(resp.userHandle) : undefined,
    },
  }

  await postWebAuthn<void>(
    `/api/auth/passkey/login/finish?challenge_id=${encodeURIComponent(challenge_id)}`,
    translate(getLocale(), 'auth.passkeyLoginFailed'),
    payload,
  )
}
