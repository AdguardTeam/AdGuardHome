import { afterEach, describe, expect, test, vi } from 'vitest';

import intl from 'panel/common/intl';
import { FILTERING_REASON_TO_QUERY_STATUS, getFilteringReasonsByStatus } from 'panel/helpers/queryLog';
import { FILTERED_STATUS, SPECIAL_FILTER_ID } from '../helpers/constants';
import { filterLogsByStatus, getQueryStatusKey } from '../helpers/queryLog';
import {
    getClientDisplayName,
    getProtocolName,
    getQueryReasonLabel,
    getQueryReasonDetails,
    getQueryReasonKey,
    getQueryStatusLabel,
    hasPersistentClient,
} from '../components/QueryLog/helpers';
import { copy } from './helpers/copy';

afterEach(() => {
    vi.restoreAllMocks();
});

describe('hasPersistentClient', () => {
    const ids = new Set(['192.0.2.1', 'laptop', 'phone', '']);

    test('matches the client address, client ID or an additional identifier', () => {
        expect(hasPersistentClient({ client: '192.0.2.1' }, ids)).toBe(true);
        expect(hasPersistentClient({ client: '192.0.2.2', client_id: 'laptop' }, ids)).toBe(true);
        expect(
            hasPersistentClient({ client: '192.0.2.3', client_info: { ids: ['x', 'phone'] } }, ids),
        ).toBe(true);
    });

    test('ignores empty identifiers and does not match partial addresses', () => {
        expect(hasPersistentClient({ client: '192.0.2.11', client_info: null }, ids)).toBe(false);
        const empty = { client: '', client_id: '', client_info: { ids: [''] } };
        expect(hasPersistentClient(empty, ids)).toBe(false);
    });
});

describe('getQueryStatusKey', () => {
    test('maps every backend reason to its status', () => {
        for (const [reason, status] of Object.entries(FILTERING_REASON_TO_QUERY_STATUS)) {
            expect(getQueryStatusKey(reason)).toBe(status);
        }
    });

    test('maps safe search and rewrites to rewritten status', () => {
        expect(getQueryStatusKey(FILTERED_STATUS.FILTERED_SAFE_SEARCH)).toBe('rewritten');
        expect(getQueryStatusKey(FILTERED_STATUS.REWRITE)).toBe('rewritten');
    });

    test('maps allowlisted and plain answers to allowed/processed', () => {
        expect(getQueryStatusKey(FILTERED_STATUS.NOT_FILTERED_WHITE_LIST)).toBe('allowed');
        expect(getQueryStatusKey(FILTERED_STATUS.NOT_FILTERED_NOT_FOUND)).toBe('processed');
    });

    test('maps blocklist blocks to blocked status', () => {
        expect(getQueryStatusKey(FILTERED_STATUS.FILTERED_BLACK_LIST)).toBe('blocked');
    });

    test('keeps a Filtered reason that is not a block out of the blocked status', () => {
        expect(getQueryStatusKey(FILTERED_STATUS.FILTERED_INVALID)).toBe('error');
    });

    test('falls back to processed when the reason is unknown', () => {
        expect(getQueryStatusKey('UnexpectedReason')).toBe('processed');
    });

    test('ignores inherited object properties', () => {
        expect(getQueryStatusKey('constructor')).toBe('processed');
        expect(getQueryStatusKey('toString')).toBe('processed');
    });
});

describe('getFilteringReasonsByStatus', () => {
    test('returns the backend reason list in request order', () => {
        expect(getFilteringReasonsByStatus('blocked')).toEqual([
            FILTERED_STATUS.FILTERED_BLACK_LIST,
            FILTERED_STATUS.FILTERED_SAFE_BROWSING,
            FILTERED_STATUS.FILTERED_PARENTAL,
            FILTERED_STATUS.FILTERED_BLOCKED_SERVICE,
        ]);
        expect(getFilteringReasonsByStatus('rewritten')).toEqual([
            FILTERED_STATUS.REWRITE,
            FILTERED_STATUS.REWRITE_HOSTS,
            FILTERED_STATUS.REWRITE_RULE,
            FILTERED_STATUS.FILTERED_SAFE_SEARCH,
        ]);
    });
});

describe('getQueryReasonKey', () => {
    test('keeps custom rules separate from blocklist rules', () => {
        expect(
            getQueryReasonKey(FILTERED_STATUS.FILTERED_BLACK_LIST, [
                {
                    filter_list_id: SPECIAL_FILTER_ID.CUSTOM_FILTERING_RULES,
                    text: '||example.org^',
                },
            ]),
        ).toBe('custom_filtering_rules');

        expect(
            getQueryReasonKey(FILTERED_STATUS.FILTERED_BLACK_LIST, [
                { filter_list_id: 42, text: '||example.org^' },
            ]),
        ).toBe('blocked_by_filter');
    });

    test('maps threat, parental, safe-search, allowlist, and rewrite reasons', () => {
        expect(getQueryReasonKey(FILTERED_STATUS.FILTERED_SAFE_BROWSING, [])).toBe(
            'blocked_threats',
        );
        expect(getQueryReasonKey(FILTERED_STATUS.FILTERED_PARENTAL, [])).toBe(
            'blocked_by_parental_control',
        );
        expect(getQueryReasonKey(FILTERED_STATUS.FILTERED_SAFE_SEARCH, [])).toBe('safe_search');
        expect(getQueryReasonKey(FILTERED_STATUS.NOT_FILTERED_WHITE_LIST, [])).toBe('allowlists');
        expect(getQueryReasonKey(FILTERED_STATUS.REWRITE, [])).toBe('dns_rewrites');
    });
});

describe('query log label helpers', () => {
    test('maps status keys through static intl keys', () => {
        const getMessageSpy = vi.spyOn(intl, 'getMessage').mockImplementation((key) => key);

        expect(getQueryStatusLabel('blocked')).toBe('query_log_blocked');
        expect(getQueryStatusLabel('allowed')).toBe('query_log_allowed');
        expect(getQueryStatusLabel('processed')).toBe('query_log_processed');
        expect(getQueryStatusLabel('rewritten')).toBe('query_log_rewritten');
        expect(getQueryStatusLabel('error')).toBe('error');

        expect(getMessageSpy).toHaveBeenNthCalledWith(1, 'query_log_blocked');
        expect(getMessageSpy).toHaveBeenNthCalledWith(2, 'query_log_allowed');
        expect(getMessageSpy).toHaveBeenNthCalledWith(3, 'query_log_processed');
        expect(getMessageSpy).toHaveBeenNthCalledWith(4, 'query_log_rewritten');
        expect(getMessageSpy).toHaveBeenNthCalledWith(5, 'error');
    });

    test('maps reason keys through static intl keys and keeps none literal', () => {
        const getMessageSpy = vi.spyOn(intl, 'getMessage').mockImplementation((key) => key);

        expect(getQueryReasonLabel('none')).toBe('-');
        expect(getQueryReasonLabel('blocked_by_filter')).toBe('query_log_blocked_by_filter');
        expect(getQueryReasonLabel('custom_filtering_rules')).toBe(
            'query_log_custom_filtering_rules',
        );
        expect(getQueryReasonLabel('blocked_services')).toBe('query_log_blocked_services');
        expect(getQueryReasonLabel('blocked_threats')).toBe('query_log_blocked_threats');
        expect(getQueryReasonLabel('blocked_by_parental_control')).toBe(
            'query_log_blocked_by_parental_control',
        );
        expect(getQueryReasonLabel('safe_search')).toBe('query_log_safe_search');
        expect(getQueryReasonLabel('dns_rewrites')).toBe('dns_rewrites');
        expect(getQueryReasonLabel('allowlists')).toBe('allowlists');
        expect(getQueryReasonLabel('error')).toBe('error');

        expect(getMessageSpy).toHaveBeenNthCalledWith(1, 'query_log_blocked_by_filter');
        expect(getMessageSpy).toHaveBeenNthCalledWith(2, 'query_log_custom_filtering_rules');
        expect(getMessageSpy).toHaveBeenNthCalledWith(3, 'query_log_blocked_services');
        expect(getMessageSpy).toHaveBeenNthCalledWith(4, 'query_log_blocked_threats');
        expect(getMessageSpy).toHaveBeenNthCalledWith(5, 'query_log_blocked_by_parental_control');
        expect(getMessageSpy).toHaveBeenNthCalledWith(6, 'query_log_safe_search');
        expect(getMessageSpy).toHaveBeenNthCalledWith(7, 'dns_rewrites');
        expect(getMessageSpy).toHaveBeenNthCalledWith(8, 'allowlists');
        expect(getMessageSpy).toHaveBeenNthCalledWith(9, 'error');
    });
});

describe('getClientDisplayName', () => {
    test('uses the persistent client name before the Client ID', () => {
        expect(
            getClientDisplayName({
                client: '192.168.0.10',
                client_id: 'phoneamber',
                client_info: { name: 'phone-amber', persistent: true },
            }),
        ).toBe('phone-amber');
    });

    test('uses the Client ID before a runtime hostname', () => {
        expect(
            getClientDisplayName({
                client: '192.168.0.10',
                client_id: 'phoneamber',
                client_info: { name: 'plex', persistent: false },
            }),
        ).toBe('phoneamber');
    });

    test('uses a runtime hostname when there is no Client ID', () => {
        expect(
            getClientDisplayName({
                client: '192.168.0.10',
                client_info: { name: 'plex', persistent: false },
            }),
        ).toBe('plex');
    });

    test('uses the Client ID when a persistent name is empty', () => {
        expect(
            getClientDisplayName({
                client: '192.168.0.10',
                client_id: 'phoneamber',
                client_info: { name: '', persistent: true },
            }),
        ).toBe('phoneamber');
    });

    test('uses the IP address last', () => {
        expect(getClientDisplayName({ client: '192.168.0.10', client_info: null })).toBe(
            '192.168.0.10',
        );
    });
});

describe('getProtocolName', () => {
    test('maps every supported scheme to its label', () => {
        expect(getProtocolName('doh')).toBe(copy('dns_over_https'));
        expect(getProtocolName('dot')).toBe(copy('dns_over_tls'));
        expect(getProtocolName('doq')).toBe(copy('dns_over_quic'));
        expect(getProtocolName('dnscrypt')).toBe(copy('dnscrypt'));
    });

    test('falls back to plain DNS for an empty or unknown scheme', () => {
        expect(getProtocolName('')).toBe(copy('plain_dns'));
        expect(getProtocolName('sip')).toBe(copy('plain_dns'));
    });
});

describe('getQueryReasonDetails', () => {
    const filters = [
        {
            enabled: true,
            id: 42,
            lastUpdated: '',
            name: 'AdGuard DNS filter',
            rulesCount: 0,
            url: '',
        },
    ];

    const whitelistFilters = [
        {
            enabled: true,
            id: 7,
            lastUpdated: '',
            name: "Dan Pollock's List",
            rulesCount: 0,
            url: '',
        },
    ];

    const services = [{ id: 'amazon', name: 'Amazon' }];

    test('returns filter names for blocklist and allowlist reasons', () => {
        expect(
            getQueryReasonDetails({
                elapsedMs: '17',
                filters,
                reason: FILTERED_STATUS.FILTERED_BLACK_LIST,
                rules: [{ filter_list_id: 42, text: '||example.org^' }],
                serviceName: '',
                services,
                whitelistFilters,
            }),
        ).toBe('AdGuard DNS filter');

        expect(
            getQueryReasonDetails({
                elapsedMs: '31',
                filters,
                reason: FILTERED_STATUS.NOT_FILTERED_WHITE_LIST,
                rules: [{ filter_list_id: 7, text: '@@||example.org^' }],
                serviceName: '',
                services,
                whitelistFilters,
            }),
        ).toBe("Dan Pollock's List");
    });

    test('returns the service name for blocked-services rows', () => {
        expect(
            getQueryReasonDetails({
                elapsedMs: '37',
                filters,
                reason: FILTERED_STATUS.FILTERED_BLOCKED_SERVICE,
                rules: [],
                serviceName: 'amazon',
                services,
                whitelistFilters,
            }),
        ).toBe('Amazon');
    });
});

describe('filterLogsByStatus', () => {
    type LogFixture = {
        reason: string;
        originalResponse: { value: string; type: string; ttl: number }[];
    };

    const logs: LogFixture[] = [
        { reason: FILTERED_STATUS.NOT_FILTERED_NOT_FOUND, originalResponse: [] },
        { reason: FILTERED_STATUS.FILTERED_BLACK_LIST, originalResponse: [] },
        {
            // A CNAME/IP block keeps the blocklist reason and only gains the
            // upstream answer.
            reason: FILTERED_STATUS.FILTERED_BLACK_LIST,
            originalResponse: [{ value: 'diagnostics.example.', type: 'CNAME', ttl: 300 }],
        },
        { reason: FILTERED_STATUS.NOT_FILTERED_WHITE_LIST, originalResponse: [] },
        { reason: FILTERED_STATUS.REWRITE, originalResponse: [] },
    ];

    test('filters logs by generic status category', () => {
        expect(filterLogsByStatus(logs, 'processed')).toHaveLength(1);
        expect(filterLogsByStatus(logs, 'blocked')).toHaveLength(2);
        expect(filterLogsByStatus(logs, 'allowed')).toHaveLength(1);
        expect(filterLogsByStatus(logs, 'rewritten')).toHaveLength(1);
        expect(filterLogsByStatus(logs, 'all')).toHaveLength(5);
    });

    test('keeps CNAME and IP blocks out of the rewritten status', () => {
        expect(filterLogsByStatus(logs, 'rewritten').map((log) => log.reason)).toEqual([
            FILTERED_STATUS.REWRITE,
        ]);
        expect(filterLogsByStatus(logs, 'blocked').map((log) => log.reason)).toEqual([
            FILTERED_STATUS.FILTERED_BLACK_LIST,
            FILTERED_STATUS.FILTERED_BLACK_LIST,
        ]);
    });
});
