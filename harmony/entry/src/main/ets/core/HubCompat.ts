/**
 * Protocol handshake constants and Hub compatibility evaluation (#21232).
 * Aligned with `apple/Shared/HubUpdate.swift` (`HubCompat`) and `docs/protocol/protocol.md`.
 * Zero ArkUI dependencies so Node host tests can import directly.
 */

export const CLIENT_PROTOCOL: number = 1;
export const MIN_HUB_PROTOCOL: number = 1;

export type HubCompatState = 'ok' | 'hubTooOld' | 'appTooOld';

export interface HubHelloCompatInfo {
  readonly protocol?: number;
  readonly min_app_build?: number;
}

/**
 * Evaluate compatibility between this HarmonyOS app build and the connected Hub's `hello` payload.
 * Returns `'ok'` when `hello` is absent (not yet connected).
 */
export function evaluateHubCompat(
  hello: HubHelloCompatInfo | undefined | null,
  appBuild: number = 0
): HubCompatState {
  if (!hello) return 'ok';
  const minAppBuild = typeof hello.min_app_build === 'number' && Number.isFinite(hello.min_app_build)
    ? Math.trunc(hello.min_app_build)
    : 0;
  const normalizedAppBuild = typeof appBuild === 'number' && Number.isFinite(appBuild)
    ? Math.trunc(appBuild)
    : 0;
  if (minAppBuild > 0 && normalizedAppBuild > 0 && normalizedAppBuild < minAppBuild) {
    return 'appTooOld';
  }
  const hubProtocol = typeof hello.protocol === 'number' && Number.isFinite(hello.protocol)
    ? Math.trunc(hello.protocol)
    : 0;
  if (hubProtocol < MIN_HUB_PROTOCOL) {
    return 'hubTooOld';
  }
  return 'ok';
}
