import { ApiError } from './client.ts'

export type ApiAction =
  | 'getState'
  | 'createTask'
  | 'sendTurn'
  | 'interrupt'
  | 'decide'
  | 'diff'
  | 'rewind'
  | 'verify'
  | 'harnesses'
  | 'resolveIssue'
  | 'compare'

export const notReadyMessage =
  "Workspace commands aren't available yet — the daemon is still starting or was started read-only."

export interface ErrorPresentation {
  message: string
  unauthorized: boolean
  notReady: boolean
}

export function mapApiError(
  error: unknown,
  action?: ApiAction,
  fallback = 'Request failed. Try again.',
): ErrorPresentation {
  if (!(error instanceof ApiError)) {
    return { message: fallback, unauthorized: false, notReady: false }
  }
  if (error.status === 401) {
    return { message: error.message || fallback, unauthorized: true, notReady: false }
  }
  if (error.code === 'gh_unavailable') {
    return { message: 'Install the GitHub CLI and run `gh auth login`, or type the prompt yourself.', unauthorized: false, notReady: false }
  }
  if (error.code === 'harness_unavailable') {
    return { message: "That agent isn't available in this build.", unauthorized: false, notReady: false }
  }
  if (error.code === 'not_ready') {
    if (action === 'verify') {
      return { message: 'Ledger unavailable', unauthorized: false, notReady: false }
    }
    return { message: notReadyMessage, unauthorized: false, notReady: true }
  }
  if (error.status === 409 && action === 'sendTurn') {
    return { message: 'A turn is already running.', unauthorized: false, notReady: false }
  }
  if (error.status === 409 && action === 'decide') {
    return { message: 'This approval was already resolved.', unauthorized: false, notReady: false }
  }
  if (error.status === 404 && action === 'decide') {
    return { message: 'This approval no longer exists.', unauthorized: false, notReady: false }
  }
  return { message: error.message || fallback, unauthorized: false, notReady: false }
}

export function apiErrorToast(error: unknown, action?: ApiAction, fallback?: string): string {
  return mapApiError(error, action, fallback).message
}
