import { describe, it, expect } from 'vitest';

import {
    validateHostname,
    validateHostnameNotDuplicate,
    validateLeaseTime,
} from 'panel/helpers/validators';
import { copy } from 'panel/__tests__/helpers/copy';

describe('validateHostname', () => {
    it('accepts hostnames up to the 253-char backend limit', () => {
        const value = ['a'.repeat(63), 'b'.repeat(63), 'c'.repeat(63), 'd'.repeat(61)].join('.');

        expect(value).toHaveLength(253);
        expect(validateHostname(value)).toBeUndefined();
    });

    it('rejects hostnames longer than 253 chars', () => {
        expect(validateHostname(`${'a'.repeat(63)}.${'a'.repeat(190)}`)).toBe(
            copy('form_error_hostname_length', { max: 253 }),
        );
    });

    it('keeps empty values valid', () => {
        expect(validateHostname('')).toBeUndefined();
    });

    it.each(['my-router', 'test.server', 'router.home.lan', '1-2.example', 'MyRouter.Home.LAN'])(
        'accepts the multi-label hostname %s',
        (value) => {
            expect(validateHostname(value)).toBeUndefined();
        },
    );

    // The backend punycodes such a name before storing it; the form has no IDN
    // conversion, so it rejects it instead of submitting a punycoded label.
    it('rejects an internationalized hostname instead of punycoding it', () => {
        expect(validateHostname('роутер.local')).toBe(copy('form_error_hostname_format'));
    });

    it.each([
        '-host',
        'host-',
        '-',
        'a..b',
        '.a',
        'a.',
        'a'.repeat(64),
        '192.168.1',
        '123',
    ])('rejects the malformed hostname %s', (value) => {
        expect(validateHostname(value)).toBe(copy('form_error_hostname_format'));
    });
});

describe('validateHostnameNotDuplicate', () => {
    const leases = [{ ip: '192.168.1.50', hostname: 'router' }];

    it('rejects a hostname that already exists', () => {
        expect(validateHostnameNotDuplicate(leases)('router')).toBe(
            copy('dhcp_hostname_already_added'),
        );
    });

    it('is case-insensitive', () => {
        expect(validateHostnameNotDuplicate(leases)('Router')).toBe(
            copy('dhcp_hostname_already_added'),
        );
    });

    it('excludes the lease being edited', () => {
        expect(validateHostnameNotDuplicate(leases, 'router')('router')).toBeUndefined();
    });

    it('excludes the lease being edited when only the case changed', () => {
        expect(validateHostnameNotDuplicate(leases, 'router')('Router')).toBeUndefined();
    });

    it('accepts a new hostname', () => {
        expect(validateHostnameNotDuplicate(leases)('printer')).toBeUndefined();
    });
});

describe('validateLeaseTime', () => {
    const maxLeaseTime = 4294967295;
    const formattedMax = maxLeaseTime.toLocaleString();

    it('rejects non-integer values', () => {
        expect(validateLeaseTime('1.5')).toBe(
            copy('form_value_value_from_error', { min_value: 1, max_value: formattedMax }),
        );
    });

    it('accepts an integer number of seconds', () => {
        expect(validateLeaseTime('86400')).toBeUndefined();
    });

    it('rejects values above uint32 max', () => {
        expect(validateLeaseTime(String(maxLeaseTime + 1))).toBe(
            copy('form_value_value_from_error', { min_value: 1, max_value: formattedMax }),
        );
    });
});
