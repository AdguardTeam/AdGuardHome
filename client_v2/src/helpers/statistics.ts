import intl from 'panel/common/intl';
import { DAY, HOUR } from 'panel/helpers/constants';
import { LocalStorageHelper, LOCAL_STORAGE_KEYS } from 'panel/helpers/localStorageHelper';

/**
 * Client-side search match: substring, case-insensitive.
 * A double-quoted query ("...") matches a whitespace-separated token of the
 * value exactly (so an IP matches a "IP display-name" search text).
 * Blank/whitespace/quotes-only queries match everything.
 */
export const isQueryMatch = (value: string, query: string): boolean => {
    const trimmed = query.trim();
    if (!trimmed) {
        return true;
    }

    const quoted = trimmed.match(/^"([\s\S]*)"$/);
    if (quoted) {
        return !quoted[1] || value.split(/\s+/).includes(quoted[1]);
    }

    return value.toLowerCase().includes(trimmed.toLowerCase());
};

/** Stats period saved by the dashboard; defaults to the default stats interval (24h = DAY). */
export const getStoredStatsPeriod = (): number => {
    const savedPeriod = LocalStorageHelper.getItem<number>(LOCAL_STORAGE_KEYS.STATS_PERIOD);
    return typeof savedPeriod === 'number' && Number.isFinite(savedPeriod) && savedPeriod > 0
        ? savedPeriod
        : DAY;
};

/** Maximum stats interval from the server config; falls back to DAY if the value is unexpectedly small. */
export const getClampedMaxInterval = (maxInterval: number): number =>
    maxInterval >= HOUR ? maxInterval : DAY;

/** Clamps any stats period by the maximum interval available in the stats config. */
export const clampStatsPeriod = (period: number, maxInterval: number): number =>
    Math.min(period, getClampedMaxInterval(maxInterval));

/** Saved period clamped by the maximum interval available in the stats config. */
export const getEffectiveStatsPeriod = (maxInterval: number): number =>
    clampStatsPeriod(getStoredStatsPeriod(), maxInterval);

/** Stats period from URL search params; null when absent or invalid. */
export const getStatsPeriodFromUrl = (params: { period?: string }): number | null => {
    if (params.period == null) {
        return null;
    }
    const period = Number(params.period);
    return Number.isFinite(period) && period > 0 ? period : null;
};

/** Stats period from URL (if valid, clamped by the max interval), otherwise stored/period. */
export const resolveStatsPeriod = (params: { period?: string }, maxInterval: number): number => {
    const urlPeriod = getStatsPeriodFromUrl(params);
    if (urlPeriod !== null) {
        return clampStatsPeriod(urlPeriod, maxInterval);
    }
    return getEffectiveStatsPeriod(maxInterval);
};

const getIntervalParts = (intervalMs: number) => {
    const hours = intervalMs / HOUR;
    if (hours === 24) {
        return { count: 24, unit: 'hours' as const };
    }
    const days = hours / 24;
    if (Number.isInteger(days)) {
        return { count: days, unit: 'days' as const };
    }
    return { count: Math.floor(hours), unit: 'hours' as const };
};

/** Formats an interval with the bare plural keys, e.g. "7 days" or "24 hours". */
export const formatIntervalText = (intervalMs: number): string => {
    const { count, unit } = getIntervalParts(intervalMs);
    return unit === 'days'
        ? intl.getPlural('settings_days', count)
        : intl.getPlural('settings_hours', count);
};

/** Formats an interval with the "last ..." plural keys, e.g. "Last 7 days". */
export const formatLastIntervalText = (intervalMs: number): string => {
    const { count, unit } = getIntervalParts(intervalMs);
    return unit === 'days'
        ? intl.getPlural('last_days', count)
        : intl.getPlural('last_hours', count);
};

/** Formats the DNS queries tooltip for a statistics period. */
export const formatDnsQueriesTooltip = (intervalMs: number): string => {
    if (intervalMs === DAY) {
        return intl.getMessage('dns_queries_tooltip');
    }
    const { count, unit } = getIntervalParts(intervalMs);
    return unit === 'days'
        ? intl.getPlural('dns_queries_tooltip_period_days', count)
        : intl.getPlural('dns_queries_tooltip_period_hours', count);
};

/** Percentage of a part in a total; 0 when the total is 0 (never NaN). */
export const computePercent = (count: number, total: number): number =>
    total > 0 ? (count / total) * 100 : 0;

/**
 * Formats a percentage for the stats surfaces: whole numbers for zero and for
 * shares of at least 10%, one decimal for smaller non-zero shares.
 */
export const formatPercent = (percent: number): string =>
    percent >= 10 || percent === 0 ? String(Math.round(percent)) : percent.toFixed(1);

/**
 * Sum of the response counts in a top-upstreams list.  Cache hits and queries
 * answered without an upstream are not part of the list, so a share taken from
 * this total adds up to 100%.
 */
export const sumUpstreamResponses = (responses: { count: number }[]): number =>
    responses.reduce((sum, upstream) => sum + upstream.count, 0);
