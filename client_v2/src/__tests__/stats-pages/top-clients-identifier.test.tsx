import { render, screen } from '@solidjs/testing-library';
import { HashRouter, Route } from '@solidjs/router';
import { describe, expect, it, vi, beforeEach } from 'vitest';

import { TopClientsPage } from 'panel/components/Stats/TopClientsPage';
import { byViewportWidth, mockMatchMedia } from 'panel/__tests__/helpers/matchMedia';
import { copyInDom } from 'panel/__tests__/helpers/copy';

const mocks = vi.hoisted(() => ({
    getStats: vi.fn(),
    getStatsConfig: vi.fn(),
    getAccessList: vi.fn(),
    toggleClientBlock: vi.fn(),
}));

vi.mock('panel/stores/stats', async () => {
    const { createMutable } = await import('solid-js/store');

    const statsState = createMutable({
        configLoaded: true,
        statsInitialized: true,
        interval: 24 * 60 * 60 * 1000,
        numDnsQueries: 1000,
        topClients: [
            { name: '192.168.1.0/24', count: 20 },
            { name: 'phone-amber', count: 10, info: { name: 'Tablet' } },
        ],
    });

    return { statsState, getStats: mocks.getStats, getStatsConfig: mocks.getStatsConfig };
});

vi.mock('panel/stores/access', async () => {
    const { createMutable } = await import('solid-js/store');

    const accessState = createMutable({ initialized: true, disallowed_clients: '' });

    return {
        accessState,
        getAccessList: mocks.getAccessList,
        toggleClientBlock: mocks.toggleClientBlock,
    };
});

const renderPage = () =>
    render(() => (
        <HashRouter>
            <Route path="/" component={() => <TopClientsPage />} />
        </HashRouter>
    ));

describe('TopClientsPage identifier labels', () => {
    beforeEach(() => {
        localStorage.clear();
        window.location.hash = '#/';
        vi.clearAllMocks();
        mockMatchMedia(byViewportWidth(1300));
    });

    it('labels the identifier column without using the IP address label', () => {
        renderPage();

        expect(screen.getByTestId('table-header-ip')).toHaveTextContent(
            copyInDom('client_identifier'),
        );
        expect(screen.queryByText(copyInDom('ip_address'))).not.toBeInTheDocument();
    });

    it('uses the identifier label in mobile cards and sort options', () => {
        mockMatchMedia(false);
        renderPage();

        expect(screen.getAllByText(copyInDom('client_identifier')).length).toBeGreaterThan(0);
        expect(screen.queryByText(copyInDom('ip_address'))).not.toBeInTheDocument();
    });
});
