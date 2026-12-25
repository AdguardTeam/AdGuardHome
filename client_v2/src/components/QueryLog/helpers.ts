import { format as dateFormat, isValid } from 'date-fns';

import intl from 'panel/common/intl';
import theme from 'panel/lib/theme';
import { getQueryStatusKey, type QueryStatusKey } from 'panel/helpers/queryLog';
import {
    FILTERED_STATUS,
    FILTERED_STATUS_TO_COLOR_MAP,
    QUERY_STATUS_COLORS,
    SCHEME_TO_PROTOCOL_MAP,
    DEFAULT_TIME_FORMAT,
    LONG_TIME_FORMAT,
    SPECIAL_FILTER_ID,
} from 'panel/helpers/constants';
import {
    formatElapsedMs,
    getFilterNames,
    getServiceName,
    type Filter,
} from 'panel/helpers/helpers';
import { WhoisInfo } from './types';

const parseLogDate = (time: string): Date | null => {
    const parsedTime = new Date(time);

    return isValid(parsedTime) ? parsedTime : null;
};

export type QueryReasonKey =
    | 'all'
    | 'none'
    | 'allowlists'
    | 'blocked_by_filter'
    | 'custom_filtering_rules'
    | 'blocked_services'
    | 'blocked_threats'
    | 'blocked_by_parental_control'
    | 'safe_search'
    | 'dns_rewrites'
    | 'error';

export const getQueryStatusLabel = (statusKey: Exclude<QueryStatusKey, 'all'>): string => {
    switch (statusKey) {
        case 'allowed':
            return intl.getMessage('query_log_allowed');
        case 'processed':
            return intl.getMessage('query_log_processed');
        case 'blocked':
            return intl.getMessage('query_log_blocked');
        case 'rewritten':
            return intl.getMessage('query_log_rewritten');
        case 'error':
            return intl.getMessage('error');
        default:
            return '';
    }
};

export const getQueryReasonLabel = (reasonKey: Exclude<QueryReasonKey, 'all'>): string => {
    switch (reasonKey) {
        case 'none':
            return '-';
        case 'allowlists':
            return intl.getMessage('allowlists');
        case 'blocked_by_filter':
            return intl.getMessage('query_log_blocked_by_filter');
        case 'custom_filtering_rules':
            return intl.getMessage('query_log_custom_filtering_rules');
        case 'blocked_services':
            return intl.getMessage('query_log_blocked_services');
        case 'blocked_threats':
            return intl.getMessage('query_log_blocked_threats');
        case 'blocked_by_parental_control':
            return intl.getMessage('query_log_blocked_by_parental_control');
        case 'safe_search':
            return intl.getMessage('query_log_safe_search');
        case 'dns_rewrites':
            return intl.getMessage('dns_rewrites');
        case 'error':
            return intl.getMessage('error');
        default:
            return '';
    }
};

const STATUS_COLOR_TO_CLASS: Record<string, string> = {
    [QUERY_STATUS_COLORS.RED]: theme.status.statusRed,
    [QUERY_STATUS_COLORS.GREEN]: theme.status.statusGreen,
    [QUERY_STATUS_COLORS.YELLOW]: theme.status.statusYellow,
    [QUERY_STATUS_COLORS.BLUE]: theme.status.statusBlue,
};

const PROTOCOL_LABEL_GETTERS: Record<
    (typeof SCHEME_TO_PROTOCOL_MAP)[keyof typeof SCHEME_TO_PROTOCOL_MAP],
    () => string
> = {
    dnscrypt: () => intl.getMessage('dnscrypt'),
    dns_over_https: () => intl.getMessage('dns_over_https'),
    dns_over_quic: () => intl.getMessage('dns_over_quic'),
    dns_over_tls: () => intl.getMessage('dns_over_tls'),
    plain_dns: () => intl.getMessage('plain_dns'),
};

export const getStatusClassName = (reason?: string): string =>
    STATUS_COLOR_TO_CLASS[
        FILTERED_STATUS_TO_COLOR_MAP[reason as keyof typeof FILTERED_STATUS_TO_COLOR_MAP]
    ] || '';

export const isBlockedReason = (reason?: string): boolean =>
    getQueryStatusKey(reason) === 'blocked';

export const getProtocolName = (clientProto: string): string => {
    const key = SCHEME_TO_PROTOCOL_MAP[clientProto as keyof typeof SCHEME_TO_PROTOCOL_MAP];
    if (key) {
        return PROTOCOL_LABEL_GETTERS[key]();
    }

    return PROTOCOL_LABEL_GETTERS.plain_dns();
};

export const formatLogTime = (time: string): string => {
    const parsedTime = parseLogDate(time);

    return parsedTime ? dateFormat(parsedTime, DEFAULT_TIME_FORMAT) : time;
};

export const formatLogDate = (time: string): string => {
    const parsedTime = parseLogDate(time);

    return parsedTime
        ? parsedTime.toLocaleDateString(intl.getUILanguage(), {
              day: 'numeric',
              month: 'short',
              year: 'numeric',
          })
        : time;
};

export const formatLogTimeDetailed = (time: string): string => {
    const parsedTime = parseLogDate(time);

    return parsedTime ? dateFormat(parsedTime, LONG_TIME_FORMAT) : time;
};

export const getClientLocation = (whois?: WhoisInfo | null): string =>
    [whois?.city, whois?.country].filter(Boolean).join(', ');

type ClientDisplayEntry = {
    client: string;
    client_id?: string;
    client_info?: { name?: string } | null;
};

type PersistentClientInfo = {
    name?: string;
    ids?: string[];
};

type RuntimeClientInfo = {
    ip?: string;
    name?: string;
    source?: string;
};

/**
 * Returns the name to show for a query log client.  Persistent client names
 * come first, then Client IDs, then runtime hostnames, and the IP address last.
 */
export const getClientDisplayName = (
    entry: ClientDisplayEntry,
    persistentClients: PersistentClientInfo[] = [],
    runtimeClients: RuntimeClientInfo[] = [],
): string => {
    const infoName = entry.client_info?.name || '';
    const entryIds = [entry.client_id, entry.client].filter((id): id is string => Boolean(id));
    const persistent = persistentClients.find((client) => {
        if (infoName && client.name === infoName) {
            return true;
        }

        const ids = client.ids ?? [];

        return entryIds.some((id) => ids.includes(id));
    });

    if (persistent?.name) {
        return persistent.name;
    }

    const runtimeName =
        runtimeClients.find((client) => client.ip === entry.client)?.name || '';

    if (entry.client_id && runtimeName && infoName === runtimeName) {
        return entry.client_id;
    }

    if (infoName) {
        return infoName;
    }

    if (entry.client_id) {
        return entry.client_id;
    }

    if (runtimeName) {
        return runtimeName;
    }

    return entry.client;
};

type ResponseDetailsParams = {
    elapsedMs?: string;
    filters: Filter[];
    reason?: string;
    rules: { filter_list_id?: number; text?: string }[];
    serviceName?: string;
    services?: { id: string; name: string }[];
    whitelistFilters: Filter[];
};

export const getQueryReasonKey = (
    reason?: string,
    rules: { filter_list_id?: number; text?: string }[] = [],
): Exclude<QueryReasonKey, 'all'> => {
    switch (reason) {
        case FILTERED_STATUS.NOT_FILTERED_WHITE_LIST:
            return 'allowlists';
        case FILTERED_STATUS.NOT_FILTERED_NOT_FOUND:
            return 'none';
        case FILTERED_STATUS.FILTERED_BLOCKED_SERVICE:
            return 'blocked_services';
        case FILTERED_STATUS.FILTERED_SAFE_SEARCH:
            return 'safe_search';
        case FILTERED_STATUS.REWRITE:
        case FILTERED_STATUS.REWRITE_HOSTS:
        case FILTERED_STATUS.REWRITE_RULE:
            return 'dns_rewrites';
        case FILTERED_STATUS.FILTERED_SAFE_BROWSING:
            return 'blocked_threats';
        case FILTERED_STATUS.FILTERED_PARENTAL:
            return 'blocked_by_parental_control';
        case FILTERED_STATUS.NOT_FILTERED_ERROR:
        case FILTERED_STATUS.FILTERED_INVALID:
            return 'error';
        case FILTERED_STATUS.FILTERED_BLACK_LIST:
            return rules.some(
                ({ filter_list_id }) => filter_list_id === SPECIAL_FILTER_ID.CUSTOM_FILTERING_RULES,
            )
                ? 'custom_filtering_rules'
                : 'blocked_by_filter';
        default:
            return 'none';
    }
};

export const getQueryStatusDetails = (elapsedMs: string): string =>
    formatElapsedMs(elapsedMs, intl.getMessage('milliseconds_abbreviation'));

export const getQueryReasonDetails = ({
    filters,
    reason,
    rules,
    serviceName,
    services,
    whitelistFilters,
}: ResponseDetailsParams): string => {
    switch (getQueryReasonKey(reason, rules)) {
        case 'blocked_services':
            return (
                (services && serviceName && getServiceName(services, serviceName)) ||
                serviceName ||
                ''
            );
        case 'blocked_by_filter':
        case 'allowlists':
            return getFilterNames(rules, filters, whitelistFilters).filter(Boolean).join(', ');
        default:
            return '';
    }
};

export const hasPersistentClient = (
    entry: {
        client: string;
        client_id?: string;
        client_info?: { name?: string; ids?: string[] } | null;
    },
    persistentClientIds: string[],
): boolean => {
    const entryIds = [entry.client, entry.client_id, ...(entry.client_info?.ids ?? [])].filter(
        Boolean,
    );

    return entryIds.some((entryId) => persistentClientIds.includes(entryId));
};

export const getResponseDetails = ({
    elapsedMs,
    filters,
    reason,
    rules,
    serviceName,
    services,
    whitelistFilters,
}: ResponseDetailsParams): string => {
    const formattedElapsedMs = formatElapsedMs(
        elapsedMs || '',
        intl.getMessage('milliseconds_abbreviation'),
    );

    switch (reason) {
        case FILTERED_STATUS.FILTERED_BLOCKED_SERVICE:
            return (
                (services && serviceName && getServiceName(services, serviceName)) ||
                serviceName ||
                formattedElapsedMs
            );
        case FILTERED_STATUS.FILTERED_BLACK_LIST:
        case FILTERED_STATUS.NOT_FILTERED_WHITE_LIST: {
            const filterNames = getFilterNames(rules, filters, whitelistFilters)
                .filter(Boolean)
                .join(', ');

            return filterNames || formattedElapsedMs;
        }
        default:
            return formattedElapsedMs;
    }
};

export const getBlockClientInfo = (
    ip: string,
    disallowed: boolean,
    disallowedRule: string,
    allowedClients: string[],
) => {
    const isInAllowlist = allowedClients.length > 0;
    const isLastAllowlistEntry = isInAllowlist && allowedClients.length === 1;

    return {
        isInAllowlist,
        isLastAllowlistEntry,
        disallowed,
        disallowedRule: disallowedRule || ip,
    };
};
