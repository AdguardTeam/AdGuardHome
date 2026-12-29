import { describe, it, expect, beforeEach } from 'vitest';

import { DAY, HOUR } from 'panel/helpers/constants';
import { LocalStorageHelper, LOCAL_STORAGE_KEYS } from 'panel/helpers/localStorageHelper';
import {
    clampStatsPeriod,
    computePercent,
    formatDnsQueriesTooltip,
    formatIntervalText,
    formatLastIntervalText,
    formatPercent,
    getEffectiveStatsPeriod,
    getStoredStatsPeriod,
    resolveStatsPeriod,
    sumUpstreamResponses,
} from 'panel/helpers/statistics';
import { copy, copyPlural } from './copy';

const storePeriod = (period: number) =>
    LocalStorageHelper.setItem(LOCAL_STORAGE_KEYS.STATS_PERIOD, period);

describe('clampStatsPeriod', () => {
    it('clamps a period above the max interval down to it', () => {
        expect(clampStatsPeriod(DAY * 30, DAY * 7)).toBe(DAY * 7);
    });

    it('keeps a period within the max interval as is', () => {
        expect(clampStatsPeriod(HOUR * 6, DAY * 7)).toBe(HOUR * 6);
    });

    it('falls back to DAY when the max interval is unexpectedly small', () => {
        expect(clampStatsPeriod(DAY * 30, 0)).toBe(DAY);
    });
});

describe('getStoredStatsPeriod', () => {
    beforeEach(() => localStorage.clear());

    it('defaults to DAY when nothing is stored', () => {
        expect(getStoredStatsPeriod()).toBe(DAY);
    });

    it('returns the stored period', () => {
        storePeriod(DAY * 30);
        expect(getStoredStatsPeriod()).toBe(DAY * 30);
    });

    it('ignores a non-positive stored value', () => {
        storePeriod(0);
        expect(getStoredStatsPeriod()).toBe(DAY);
    });
});

describe('getEffectiveStatsPeriod', () => {
    beforeEach(() => localStorage.clear());

    it('clamps the stored period by the max interval', () => {
        storePeriod(DAY * 90);
        expect(getEffectiveStatsPeriod(DAY * 7)).toBe(DAY * 7);
    });

    it('keeps the stored period when it is within the max interval', () => {
        storePeriod(DAY * 7);
        expect(getEffectiveStatsPeriod(DAY * 90)).toBe(DAY * 7);
    });
});

describe('resolveStatsPeriod', () => {
    beforeEach(() => localStorage.clear());

    it('prefers a valid URL period', () => {
        storePeriod(DAY);
        expect(resolveStatsPeriod({ period: String(HOUR * 6) }, DAY * 30)).toBe(HOUR * 6);
    });

    it('clamps a URL period above the max interval', () => {
        expect(resolveStatsPeriod({ period: String(DAY * 90) }, DAY * 30)).toBe(DAY * 30);
    });

    it('falls back to the stored period when the URL period is invalid', () => {
        storePeriod(DAY * 7);
        expect(resolveStatsPeriod({ period: 'nope' }, DAY * 30)).toBe(DAY * 7);
    });
});

describe('computePercent', () => {
    it('returns the part of the total as a percentage', () => {
        expect(computePercent(1, 4)).toBe(25);
    });

    it('returns 0 instead of NaN for an empty total', () => {
        expect(computePercent(5, 0)).toBe(0);
    });
});

describe('formatPercent', () => {
    it('prints whole numbers for zero and for large shares', () => {
        expect(formatPercent(0)).toBe('0');
        expect(formatPercent(10)).toBe('10');
        expect(formatPercent(99.6)).toBe('100');
        expect(formatPercent(100)).toBe('100');
    });

    it('keeps one decimal for small non-zero shares', () => {
        expect(formatPercent(8.5)).toBe('8.5');
        expect(formatPercent(9.99)).toBe('10.0');
    });
});

describe('formatIntervalText', () => {
    it('formats 24 hours with the hours key', () => {
        expect(formatIntervalText(DAY)).toBe(copyPlural('settings_hours', 24));
    });

    it('formats whole days with the days key', () => {
        expect(formatIntervalText(DAY * 7)).toBe(copyPlural('settings_days', 7));
        expect(formatIntervalText(DAY * 365)).toBe(copyPlural('settings_days', 365));
    });

    it('formats partial days with the floored hours key', () => {
        expect(formatIntervalText(DAY + 12 * HOUR)).toBe(copyPlural('settings_hours', 36));
    });
});

describe('formatLastIntervalText', () => {
    it('formats 24 hours with the last-hours key', () => {
        expect(formatLastIntervalText(DAY)).toBe(copyPlural('last_hours', 24));
    });

    it('formats whole days with the last-days key', () => {
        expect(formatLastIntervalText(DAY * 7)).toBe(copyPlural('last_days', 7));
    });

    it('formats partial days with the floored last-hours key', () => {
        expect(formatLastIntervalText(DAY + 12 * HOUR)).toBe(copyPlural('last_hours', 36));
    });
});

describe('formatDnsQueriesTooltip', () => {
    it('uses the default 24-hour tooltip for DAY', () => {
        expect(formatDnsQueriesTooltip(DAY)).toBe(copy('dns_queries_tooltip'));
    });

    it('formats whole-day periods with the days plural key', () => {
        expect(formatDnsQueriesTooltip(DAY * 7)).toBe(
            copyPlural('dns_queries_tooltip_period_days', 7),
        );
        expect(formatDnsQueriesTooltip(DAY * 365)).toBe(
            copyPlural('dns_queries_tooltip_period_days', 365),
        );
    });

    it('formats hour periods with the hours plural key', () => {
        expect(formatDnsQueriesTooltip(HOUR)).toBe(
            copyPlural('dns_queries_tooltip_period_hours', 1),
        );
        expect(formatDnsQueriesTooltip(HOUR * 6)).toBe(
            copyPlural('dns_queries_tooltip_period_hours', 6),
        );
    });

    it('formats partial days with the floored hours plural key', () => {
        expect(formatDnsQueriesTooltip(DAY + 12 * HOUR)).toBe(
            copyPlural('dns_queries_tooltip_period_hours', 36),
        );
    });
});

describe('sumUpstreamResponses', () => {
    it('adds the response counts', () => {
        expect(sumUpstreamResponses([{ count: 600 }, { count: 500 }, { count: 200 }])).toBe(
            1300,
        );
    });

    it('returns 0 for an empty list', () => {
        expect(sumUpstreamResponses([])).toBe(0);
    });
});
