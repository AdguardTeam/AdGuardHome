import type { DNSConfigBlockingMode, SafeSearchConfig } from 'panel/api/model';

export const R_URL_REQUIRES_PROTOCOL = /^https?:\/\/[^/\s]+(\/.*)?$/;

// matches hostname or *.wildcard
export const R_HOST = /^(\*\.)?[\w.-]+$/;

// Matches a canonical dotted-decimal IPv4 address: four octets, no leading
// zeros.  Mirrors the spellings netip.ParseAddr accepts, so the form never
// accepts a value the server would refuse (e.g. 192.168.01.1).
export const R_IPV4 = /^(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}$/;

// Mirrors the backend's net.ParseMAC: exactly two hex digits per field, a
// uniform separator, and the six-, eight-, and twenty-octet field counts
// (EUI-48, EUI-64, and InfiniBand link-layer addresses), so over-long fields
// and mixed separators are rejected by the form as well.
export const R_MAC =
    /^(([a-fA-F0-9]{2}:){5}[a-fA-F0-9]{2})$|^(([a-fA-F0-9]{2}-){5}[a-fA-F0-9]{2})$|^(([a-fA-F0-9]{2}:){7}[a-fA-F0-9]{2})$|^(([a-fA-F0-9]{2}-){7}[a-fA-F0-9]{2})$|^(([a-fA-F0-9]{2}:){19}[a-fA-F0-9]{2})$|^(([a-fA-F0-9]{2}-){19}[a-fA-F0-9]{2})$|^(([a-fA-F0-9]{4}\.){2}[a-fA-F0-9]{4})$|^(([a-fA-F0-9]{4}\.){3}[a-fA-F0-9]{4})$|^(([a-fA-F0-9]{4}\.){9}[a-fA-F0-9]{4})$/;
export const R_MAC_WITHOUT_COLON =
    /^([a-fA-F0-9]{2}){5}([a-fA-F0-9]{2})$|^([a-fA-F0-9]{2}){7}([a-fA-F0-9]{2})$/;

export const R_DOMAIN = /^([a-zA-Z0-9][a-zA-Z0-9-_]*\.)*[a-zA-Z0-9]*[a-zA-Z0-9-_]*[[a-zA-Z0-9]+$/;

export const R_PATH_LAST_PART = /\/[^/]*$/;

// eslint-disable-next-line no-control-regex
export const R_UNIX_ABSOLUTE_PATH = /^(\/[^/\x00]+)+$/;

export const R_WIN_ABSOLUTE_PATH =
    // eslint-disable-next-line no-control-regex
    /^([a-zA-Z]:)?(\\|\/)(?:[^\\/:*?"<>|\x00]+\\)*[^\\/:*?"<>|\x00]*$/;

// Mirrors the backend's netutil.ValidateHostnameLabel: 1–63 alphanumerics and
// hyphens, with the first and last runes alphanumeric, so values like "-abc"
// or "abc-" are rejected by the server.  Lowercase only is an intentional UI
// restriction for persistent clients and mobile config forms.
export const R_CLIENT_ID = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;

// Access-list ClientIDs allow uppercase letters.  The backend accepts them as
// they are and normalizes them separately.
export const R_ACCESS_CLIENT_ID = /^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$/;

// A single ASCII hostname label, the shape the backend's
// netutil.ValidateHostnameLabel enforces: 1–63 alphanumerics and hyphens,
// alphanumeric first and last.  Unlike R_CLIENT_ID, this is not a client
// identifier, so a caller that mirrors a lowercasing rule does the lowercasing
// itself.
export const R_HOSTNAME_LABEL = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;

export const MIN_PASSWORD_LENGTH = 8;
export const MAX_PASSWORD_LENGTH = 72;

export const HTML_PAGES = {
    INSTALL: '/install.html',
    LOGIN: '/login.html',
    FORGOT_PASSWORD: '/forgot_password.html',
    MAIN: '/',
};

export const LANGUAGE_QUERY_PARAM = 'lang';

export const STATS_NAMES = {
    avg_processing_time: 'average_processing_time',
    blocked_filtering: 'Blocked by filters',
    dns_queries: 'DNS queries',
    replaced_parental: 'stats_adult',
    replaced_safebrowsing: 'stats_malware_phishing',
    replaced_safesearch: 'enforced_save_search',
};

export const REPOSITORY = {
    URL: 'https://github.com/AdguardTeam/AdGuardHome',
    TRACKERS_DB:
        'https://github.com/AdguardTeam/AdGuardHome/tree/master/client_v2/src/helpers/trackers/trackers.json',
    ISSUES: 'https://github.com/AdguardTeam/AdGuardHome/issues/new/choose',
    RELEASE_NOTES: 'https://github.com/AdguardTeam/AdGuardHome/releases',
};

export const CLIENT_ID_LINK = 'https://github.com/AdguardTeam/AdGuardHome/wiki/Clients#clientid';
export const LETSENCRYPT_LINK = 'https://letsencrypt.org/';
export const MANUAL_UPDATE_LINK =
    'https://github.com/AdguardTeam/AdGuardHome/wiki/FAQ#manual-update';
export const PORT_53_FAQ_LINK = 'https://github.com/AdguardTeam/AdGuardHome/wiki/FAQ#bindinuse';
export const PRIVACY_POLICY_LINK =
    'https://link.adtidy.org/forward.html?action=privacy&from=ui&app=home';
export const TERMS_LINK =
    'https://link.adtidy.org/forward.html?action=terms_and_conditions&from=ui&app=home';
export const UPSTREAM_CONFIGURATION_WIKI_LINK =
    'https://github.com/AdguardTeam/AdGuardHome/wiki/Configuration#upstreams';

export const ADDRESS_IN_USE_TEXT = 'address already in use';

export const INSTALL_FIRST_STEP = 1;
export const INSTALL_TOTAL_STEPS = 6;

export const STANDARD_DNS_PORT = 53;
export const STANDARD_WEB_PORT = 80;
export const STANDARD_HTTPS_PORT = 443;
export const DNS_OVER_TLS_PORT = 853;
export const DNS_OVER_QUIC_PORT = 853;
export const MAX_PORT = 65535;

export const EMPTY_DATE = '0001-01-01T00:00:00Z';

export const DEBOUNCE_TIMEOUT = 300;
export const DEBOUNCE_FILTER_TIMEOUT = 500;
export const CHECK_TIMEOUT = 1000;

export const UNSAFE_PORTS = [
    1, 7, 9, 11, 13, 15, 17, 19, 20, 21, 22, 23, 25, 37, 42, 43, 53, 77, 79, 87, 95, 101, 102, 103,
    104, 109, 110, 111, 113, 115, 117, 119, 123, 135, 139, 143, 179, 389, 465, 512, 513, 514, 515,
    526, 530, 531, 532, 540, 556, 563, 587, 601, 636, 993, 995, 2049, 3659, 4045, 6000, 6665, 6666,
    6667, 6668, 6669,
];

export const ALL_INTERFACES_IP = '0.0.0.0';

export const STATUS_RESPONSE = {
    YES: 'yes',
    NO: 'no',
    ERROR: 'error',
} as const;

export const MODAL_TYPE = {
    SELECT_MODAL_TYPE: 'SELECT_MODAL_TYPE',
    ADD_FILTERS: 'ADD_FILTERS',
    EDIT_FILTERS: 'EDIT_FILTERS',
    CHOOSE_FILTERING_LIST: 'CHOOSE_FILTERING_LIST',
    ADD_REWRITE: 'ADD_REWRITE',
    EDIT_REWRITE: 'EDIT_REWRITE',
    DELETE_REWRITE: 'DELETE_REWRITE',
    EDIT_LEASE: 'EDIT_LEASE',
    ADD_LEASE: 'ADD_LEASE',
    ADD_CLIENT: 'ADD_CLIENT',
    EDIT_CLIENT: 'EDIT_CLIENT',
    ADD_BLOCKLIST: 'ADD_BLOCKLIST',
    EDIT_BLOCKLIST: 'EDIT_BLOCKLIST',
    DELETE_BLOCKLIST: 'DELETE_BLOCKLIST',
    ADD_ALLOWLIST: 'ADD_ALLOWLIST',
    EDIT_ALLOWLIST: 'EDIT_ALLOWLIST',
    DELETE_ALLOWLIST: 'DELETE_ALLOWLIST',
    FILTER_UPDATE: 'FILTER_UPDATE',
} as const;

export type ModalType = (typeof MODAL_TYPE)[keyof typeof MODAL_TYPE];

export const TAB_TYPE = {
    LIST: 'list',
    MANUAL: 'manual',
} as const;

export const ENCRYPTION_SOURCE = {
    PATH: 'path',
    CONTENT: 'content',
};

export const FILTERED = 'Filtered';

export const HOUR = 60 * 60 * 1000;

export const DAY = HOUR * 24;

export const STATS_INTERVALS_DAYS = [6 * HOUR, DAY, DAY * 7, DAY * 30, DAY * 90];

export const QUERY_LOG_INTERVALS_DAYS = [HOUR * 6, DAY, DAY * 7, DAY * 30, DAY * 90];

export const RETENTION_CUSTOM = 1;

export const BLOCKING_MODES: { readonly [K in DNSConfigBlockingMode]: K } = {
    default: 'default',
    refused: 'refused',
    nxdomain: 'nxdomain',
    noerror: 'noerror',
    null_ip: 'null_ip',
    custom_ip: 'custom_ip',
};

export const EDNS_MODES = {
    default: 'default',
    custom: 'custom',
};

export const THEMES = {
    auto: 'auto',
    dark: 'dark',
    light: 'light',
} as const;

export type SafeSearchProviderKey = Exclude<keyof SafeSearchConfig, 'enabled'>;

export const SAFE_SEARCH_PROVIDERS: Record<SafeSearchProviderKey, string> = {
    google: 'Google',
    youtube: 'YouTube',
    bing: 'Bing',
    duckduckgo: 'DuckDuckGo',
    yandex: 'Yandex',
    pixabay: 'Pixabay',
    ecosia: 'Ecosia',
};

export const SAFE_SEARCH_PROVIDER_KEYS = Object.keys(
    SAFE_SEARCH_PROVIDERS,
) as SafeSearchProviderKey[];

export const WHOIS_ICONS = {
    location: 'location',
    orgname: 'network',
    netname: 'network',
    descr: '',
};

export const DEFAULT_LOGS_FILTER = {
    search: '',
    status: 'all',
    reason: 'all',
};

export type QueryLogFilter = {
    search: string;
    status: string;
    reason: string;
};

export const QUERY_LOGS_PAGE_LIMIT = 20;

export const FILTERED_STATUS = {
    FILTERED_BLACK_LIST: 'FilteredBlackList',
    NOT_FILTERED_WHITE_LIST: 'NotFilteredWhiteList',
    NOT_FILTERED_NOT_FOUND: 'NotFilteredNotFound',
    NOT_FILTERED_ERROR: 'NotFilteredError',
    FILTERED_INVALID: 'FilteredInvalid',
    FILTERED_BLOCKED_SERVICE: 'FilteredBlockedService',
    REWRITE: 'Rewrite',
    REWRITE_HOSTS: 'RewriteEtcHosts',
    REWRITE_RULE: 'RewriteRule',
    FILTERED_SAFE_SEARCH: 'FilteredSafeSearch',
    FILTERED_SAFE_BROWSING: 'FilteredSafeBrowsing',
    FILTERED_PARENTAL: 'FilteredParental',
} as const;

export const QUERY_LOG_STATUS_FILTER = {
    ALL: {
        QUERY: 'all',
    },
    PROCESSED: {
        QUERY: 'processed',
    },
    ALLOWED: {
        QUERY: 'allowed',
    },
    BLOCKED: {
        QUERY: 'blocked',
    },
    REWRITTEN: {
        QUERY: 'rewritten',
    },
} as const;

export const QUERY_LOG_STATUS_FILTER_QUERIES = Object.values(QUERY_LOG_STATUS_FILTER).reduce(
    (
        acc: Record<string, string>,
        {
            QUERY,
        }: {
            QUERY: string;
        },
    ) => {
        acc[QUERY] = QUERY;
        return acc;
    },
    {},
);

export const QUERY_LOG_REASON_FILTER = {
    ALL: {
        QUERY: 'all',
    },
    BLOCKED_BY_FILTER: {
        QUERY: 'FilteredBlackList',
    },
    BLOCKED_SERVICES: {
        QUERY: 'FilteredBlockedService',
    },
    BLOCKED_BY_THREATS: {
        QUERY: 'FilteredSafeBrowsing',
    },
    BLOCKED_BY_PARENTAL_CONTROL: {
        QUERY: 'FilteredParental',
    },
    DNS_REWRITES: {
        QUERY: 'Rewrite',
    },
    SAFE_SEARCH: {
        QUERY: 'FilteredSafeSearch',
    },
} as const;

export const QUERY_LOG_REASON_FILTER_QUERIES = Object.values(QUERY_LOG_REASON_FILTER).reduce(
    (
        acc: Record<string, string>,
        {
            QUERY,
        }: {
            QUERY: string;
        },
    ) => {
        acc[QUERY] = QUERY;
        return acc;
    },
    {},
);

export const QUERY_STATUS_COLORS = {
    BLUE: 'blue',
    GREEN: 'green',
    RED: 'red',
    WHITE: 'white',
    YELLOW: 'yellow',
} as const;

export const FILTERED_STATUS_TO_COLOR_MAP = {
    [FILTERED_STATUS.NOT_FILTERED_WHITE_LIST]: QUERY_STATUS_COLORS.GREEN,
    [FILTERED_STATUS.NOT_FILTERED_NOT_FOUND]: QUERY_STATUS_COLORS.WHITE,
    [FILTERED_STATUS.FILTERED_BLOCKED_SERVICE]: QUERY_STATUS_COLORS.RED,
    [FILTERED_STATUS.FILTERED_SAFE_SEARCH]: QUERY_STATUS_COLORS.YELLOW,
    [FILTERED_STATUS.FILTERED_BLACK_LIST]: QUERY_STATUS_COLORS.RED,
    [FILTERED_STATUS.REWRITE]: QUERY_STATUS_COLORS.YELLOW,
    [FILTERED_STATUS.REWRITE_HOSTS]: QUERY_STATUS_COLORS.YELLOW,
    [FILTERED_STATUS.REWRITE_RULE]: QUERY_STATUS_COLORS.YELLOW,
    [FILTERED_STATUS.FILTERED_SAFE_BROWSING]: QUERY_STATUS_COLORS.RED,
    [FILTERED_STATUS.FILTERED_PARENTAL]: QUERY_STATUS_COLORS.RED,
    [FILTERED_STATUS.NOT_FILTERED_ERROR]: QUERY_STATUS_COLORS.RED,
    [FILTERED_STATUS.FILTERED_INVALID]: QUERY_STATUS_COLORS.RED,
} as const;

export const DEFAULT_TIME_FORMAT = 'HH:mm:ss';

export const LONG_TIME_FORMAT = 'HH:mm:ss.SSS';

export const DEFAULT_SHORT_DATE_FORMAT_OPTIONS = {
    year: 'numeric',
    month: 'numeric',
    day: 'numeric',
    hour12: false,
} as const;

export const DEFAULT_DATE_FORMAT_OPTIONS = {
    year: 'numeric',
    month: 'numeric',
    day: 'numeric',
    hour: 'numeric',
    hourCycle: 'h23',
    minute: 'numeric',
} as const;

export const SHORT_DATE_FORMAT_OPTIONS = {
    day: 'numeric',
    month: 'short',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    hourCycle: 'h23',
} as const;

export const DETAILED_DATE_FORMAT_OPTIONS = {
    ...DEFAULT_DATE_FORMAT_OPTIONS,
    month: 'long',
} as const;

export const SPECIAL_FILTER_ID = {
    CUSTOM_FILTERING_RULES: 0,
    SYSTEM_HOSTS: -1,
    BLOCKED_SERVICES: -2,
    PARENTAL: -3,
    SAFE_BROWSING: -4,
    SAFE_SEARCH: -5,
};

export const BLOCK_ACTIONS = {
    BLOCK: 'block',
    UNBLOCK: 'unblock',
};

export const SCHEME_TO_PROTOCOL_MAP = {
    dnscrypt: 'dnscrypt',
    doh: 'dns_over_https',
    dot: 'dns_over_tls',
    doq: 'dns_over_quic',
    '': 'plain_dns',
} as const;

export const DNS_REQUEST_OPTIONS = {
    PARALLEL: 'parallel',
    FASTEST_ADDR: 'fastest_addr',
    LOAD_BALANCING: 'load_balance',
} as const;

export const SECONDS_IN_DAY = 60 * 60 * 24;

export const UINT32_RANGE = {
    MIN: 0,
    MAX: 4294967295,
};

/**
 * Max hostname length in bytes (RFC 1035).  Mirrors the backend check
 * `netutil.MaxDomainNameLen` (github.com/AdguardTeam/golibs) used when
 * adding static leases in `internal/dhcpd`.
 */
export const MAX_HOSTNAME_LENGTH = 253;

/**
 * Default DNS cache size (4 MiB), matching the backend default
 * (`internal/home/config.go`, `CacheSize: 4 * 1024 * 1024`).
 */
export const DEFAULT_DNS_CACHE_SIZE = 4 * 1024 * 1024;

export const RETENTION_RANGE = {
    MIN: 1,
    MAX: 365 * 24,
};

export const RATE_LIMIT = {
    MIN: 0,
    MAX: UINT32_RANGE.MAX,
};

export const IPV4_SUBNET_PREFIX = {
    MIN: 0,
    MAX: 32,
    DEFAULT: 24,
};

export const IPV6_SUBNET_PREFIX = {
    MIN: 0,
    MAX: 128,
    DEFAULT: 56,
};

export const IP_VERSION = {
    V4: 'IPv4',
    V6: 'IPv6',
} as const;

export const UPSTREAM_TIMEOUT = {
    MIN: 1,
    MAX: UINT32_RANGE.MAX,
};

export const DHCP_VALUES_PLACEHOLDERS = {
    ipv4: {
        gateway_ip: '192.168.1.1',
        subnet_mask: '255.255.255.0',
        range_start: '192.168.1.100',
        range_end: '192.168.1.200',
        lease_duration: SECONDS_IN_DAY.toString(),
    },
    ipv6: {
        range_start: '2001::1',
        lease_duration: SECONDS_IN_DAY.toString(),
    },
};

export const TOAST_TYPES = {
    SUCCESS: 'success',
    ERROR: 'error',
    NOTICE: 'notice',
    WARNING: 'warning',
};

export const SUCCESS_TOAST_TIMEOUT = 5000;

export const ONE_SECOND_IN_MS = 1000;
export const FAILURE_TOAST_TIMEOUT = 10000;

export const TOAST_TIMEOUTS = {
    [TOAST_TYPES.SUCCESS]: SUCCESS_TOAST_TIMEOUT,
    [TOAST_TYPES.ERROR]: FAILURE_TOAST_TIMEOUT,
    [TOAST_TYPES.NOTICE]: FAILURE_TOAST_TIMEOUT,
    [TOAST_TYPES.WARNING]: FAILURE_TOAST_TIMEOUT,
};

export const ADDRESS_TYPES = {
    IP: 'IP',
    CIDR: 'CIDR',
    CLIENT_ID: 'CLIENT_ID',
    UNKNOWN: 'UNKNOWN',
};

export const COMMENT_LINE_DEFAULT_TOKEN = '#';
export const COMMENT_LINE_TOKENS = ['#', '!'] as const;
export type CommentLineToken = (typeof COMMENT_LINE_TOKENS)[number];

export const MOBILE_CONFIG_LINKS = {
    DOT: 'apple/dot.mobileconfig',
    DOH: 'apple/doh.mobileconfig',
};

// Timings for disable protection in milliseconds
export const DISABLE_PROTECTION_TIMINGS = {
    HALF_MINUTE: 30 * 1000,
    MINUTE: 60 * 1000,
    TEN_MINUTES: 10 * 60 * 1000,
    HOUR: 60 * 60 * 1000,
    TOMORROW: 24 * 60 * 60 * 1000,
};

export const MOBILE_TABLE_MAX_ROWS = 5;

export const TIME_UNITS = {
    HOURS: 'hours',
    DAYS: 'days',
};

export const DNS_RECORD_TYPES = [
    'A',
    'AAAA',
    'AFSDB',
    'APL',
    'CAA',
    'CDNSKEY',
    'CDS',
    'CERT',
    'CNAME',
    'CSYNC',
    'DHCID',
    'DLV',
    'DNAME',
    'DNSKEY',
    'DS',
    'EUI48',
    'EUI64',
    'HINFO',
    'HIP',
    'HTTPS',
    'IPSECKEY',
    'KEY',
    'KX',
    'LOC',
    'MX',
    'NAPTR',
    'NS',
    'NSEC',
    'NSEC3',
    'NSEC3PARAM',
    'OPENPGPKEY',
    'PTR',
    'RP',
    'RRSIG',
    'SIG',
    'SMIMEA',
    'SOA',
    'SRV',
    'SSHFP',
    'SVCB',
    'TA',
    'TKEY',
    'TLSA',
    'TSIG',
    'TXT',
    'URI',
    'ZONEMD',
];
