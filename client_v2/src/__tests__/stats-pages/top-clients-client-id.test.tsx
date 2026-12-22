import { render, screen, fireEvent } from '@solidjs/testing-library';
import { HashRouter, Route } from '@solidjs/router';
import { describe, it, expect, vi, beforeEach } from 'vitest';

import { TopClientsPage } from 'panel/components/Stats/TopClientsPage';
import { byViewportWidth, mockMatchMedia } from 'panel/__tests__/helpers/matchMedia';
import { copy, copyInDom } from 'panel/__tests__/helpers/copy';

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
            { name: '10.0.0.10', count: 10 },
            { name: '10.0.0.2', count: 20 },
            { name: '192.168.1.0/24', count: 30 },
            { name: 'client-10', count: 40, info: { name: 'Tablet' } },
            { name: 'client-2', count: 50, info: { name: 'Phone' } },
            { name: '00:1A:2B:3C:4D:5E', count: 60, info: { name: 'TV' } },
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

const clientIdCells = () =>
    screen.getAllByTestId('client-ip-cell').map((cell) => cell.textContent);

describe('TopClientsPage Client ID column', () => {
    beforeEach(() => {
        localStorage.clear();
        window.location.hash = '#/';
        vi.clearAllMocks();
        mockMatchMedia(byViewportWidth(1300));
    });

    it('labels the column Client ID', () => {
        renderPage();

        expect(screen.getByTestId('table-header-ip')).toHaveTextContent(
            copyInDom('client_id_table_header'),
        );
        expect(screen.queryByText(copyInDom('ip_address'))).not.toBeInTheDocument();
    });

    it('sorts Client IDs by value type and natural number order', () => {
        renderPage();

        fireEvent.click(screen.getByTestId('table-header-ip'));

        expect(clientIdCells()).toEqual([
            '10.0.0.2',
            '10.0.0.10',
            '192.168.1.0/24',
            '00:1A:2B:3C:4D:5E',
            'client-2',
            'client-10',
        ]);
    });

    it('uses the Client ID label in mobile cards', () => {
        mockMatchMedia(false);
        renderPage();

        expect(screen.getAllByText(copyInDom('client_id_table_header')).length).toBeGreaterThan(0);
        expect(screen.queryByText(copyInDom('ip_address'))).not.toBeInTheDocument();
        expect(copy('sort_client_id_asc')).not.toContain('IP');
    });
});
