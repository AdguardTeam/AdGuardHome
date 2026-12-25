import { render, screen, fireEvent } from '@solidjs/testing-library';
import { describe, expect, it, vi } from 'vitest';

import { ClientCell } from 'panel/components/QueryLog/blocks/LogTable/blocks/ClientCell';
import type { NormalizedQueryLogItem } from 'panel/helpers/helpers';

const makeEntry = (
    overrides: Partial<NormalizedQueryLogItem> = {},
): NormalizedQueryLogItem => ({
    time: '2026-08-25T10:00:00Z',
    domain: 'example.org',
    unicodeName: 'example.org',
    type: 'A',
    response: [],
    client: '192.168.0.10',
    client_info: null,
    rules: [],
    originalResponse: [],
    tracker: null,
    ...overrides,
});

describe('Query log client cell', () => {
    it('shows the persistent client name before the identifier address', () => {
        const onSearchSelect = vi.fn(() => vi.fn());

        render(() => (
            <ClientCell
                onSearchSelect={onSearchSelect}
                row={makeEntry({
                    client_id: 'phoneamber',
                    client_info: {
                        name: 'phone-amber',
                        persistent: true,
                        disallowed: false,
                        disallowed_rule: '',
                        whois: {},
                    },
                })}
            />
        ));

        const buttons = screen.getAllByRole('button');
        expect(buttons.map((button) => button.textContent)).toEqual([
            'phone-amber',
            '192.168.0.10',
        ]);

        fireEvent.click(buttons[0]);
        expect(onSearchSelect).toHaveBeenCalledWith('phone-amber');

        fireEvent.click(buttons[1]);
        expect(onSearchSelect).toHaveBeenCalledWith('192.168.0.10');
    });

    it('shows the Client ID before a runtime hostname', () => {
        render(() => (
            <ClientCell
                onSearchSelect={vi.fn(() => vi.fn())}
                row={makeEntry({
                    client_id: 'phoneamber',
                    client_info: {
                        name: 'plex',
                        persistent: false,
                        disallowed: false,
                        disallowed_rule: '',
                        whois: {},
                    },
                })}
            />
        ));

        expect(screen.getAllByRole('button').map((button) => button.textContent)).toEqual([
            'phoneamber',
            '192.168.0.10',
        ]);
    });

    it('shows the IP address alone when no other identifier exists', () => {
        render(() => <ClientCell onSearchSelect={vi.fn(() => vi.fn())} row={makeEntry()} />);

        expect(screen.getAllByRole('button').map((button) => button.textContent)).toEqual([
            '192.168.0.10',
        ]);
    });
});
