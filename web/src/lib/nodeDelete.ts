import type { QueryClient, QueryKey } from '@tanstack/query-core';

/**
 * Puts a deleted node out of the cached node list so it stays out.
 *
 * Deleting a node waits for the node's agent to be reset (up to several
 * seconds), while the node list keeps polling. A poll that the server
 * answered before the delete committed still lists the node; if it lands
 * after the delete's answer it would put the node back on the page, so the
 * delete looked like it failed and had to be pressed again. Any such fetch
 * is cancelled first (its answer is dropped), then the node is removed and
 * the list fetched again, which now runs after the delete committed.
 */
export async function settleNodeDeleted(qc: QueryClient, key: QueryKey, id: number): Promise<void> {
  await qc.cancelQueries({ queryKey: key });
  qc.setQueryData<Array<{ id: number }>>(key, (old) => old?.filter((x) => x.id !== id));
  await qc.invalidateQueries({ queryKey: key });
}

/** A delete answered "not found" means the node is already gone (an earlier
 * press went through): treat it as deleted instead of showing an error. */
export const alreadyDeleted = (e: unknown) => !!e && typeof e === 'object' && (e as { status?: number; code?: string }).status === 404 && (e as { code?: string }).code === 'not_found';
