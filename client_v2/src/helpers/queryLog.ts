import type { FilteringReason } from 'panel/api/model/filteringReason';

export type QueryStatus = 'allowed' | 'processed' | 'blocked' | 'rewritten' | 'error';

export type QueryStatusKey = 'all' | QueryStatus;

/**
 * The single source of truth for a log row's status. The table is exhaustive
 * over the backend reasons, so a new reason fails to compile until it gets
 * one; the blocklist status and the reason param sent to the backend both
 * derive from it.
 */
export const FILTERING_REASON_TO_QUERY_STATUS = {
    NotFilteredNotFound: 'processed',
    NotFilteredWhiteList: 'allowed',
    NotFilteredError: 'error',
    FilteredBlackList: 'blocked',
    FilteredSafeBrowsing: 'blocked',
    FilteredParental: 'blocked',
    FilteredBlockedService: 'blocked',
    FilteredInvalid: 'error',
    Rewrite: 'rewritten',
    RewriteEtcHosts: 'rewritten',
    RewriteRule: 'rewritten',
    FilteredSafeSearch: 'rewritten',
} as const satisfies Record<FilteringReason, QueryStatus>;

const statusByReason: Record<string, QueryStatus> = FILTERING_REASON_TO_QUERY_STATUS;

// A CNAME/IP block keeps the FilteredBlackList reason and only adds the
// upstream answer, so the status must never come from `original_answer`.
export const getQueryStatusKey = (reason?: string): QueryStatus =>
    reason && Object.hasOwn(statusByReason, reason) ? statusByReason[reason] : 'processed';

export const getFilteringReasonsByStatus = (status: QueryStatus): FilteringReason[] =>
    (Object.keys(FILTERING_REASON_TO_QUERY_STATUS) as FilteringReason[]).filter(
        (reason) => FILTERING_REASON_TO_QUERY_STATUS[reason] === status,
    );

export const filterLogsByStatus = <T extends { reason?: string }>(
    logs: T[],
    status: QueryStatusKey | string,
): T[] => {
    if (status === 'all') {
        return logs;
    }

    return logs.filter((log) => getQueryStatusKey(log.reason) === status);
};
