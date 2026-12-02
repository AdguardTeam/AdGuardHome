import { render, screen, fireEvent } from '@solidjs/testing-library';
import { HashRouter, Route } from '@solidjs/router';
import { describe, it, expect, vi, beforeEach } from 'vitest';

import { TopClientsPage } from 'panel/components/Stats/TopClientsPage';
import { byViewportWidth, mockMatchMedia } from 'panel/__tests__/helpers/matchMedia';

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
            { name: '192.168.1.5', count: 20, info: { name: 'laptop' } },
            { name: '9.0.0.1', count: 30 },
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

const ipCells = () => screen.getAllByTestId('client-ip-cell').map((cell) => cell.textContent);

describe('TopClientsPage name sorting', () => {
    beforeEach(() => {
        localStorage.clear();
        window.location.hash = '#/';
        vi.clearAllMocks();
        mockMatchMedia(byViewportWidth(1300));
    });

    it('groups unnamed clients before named ones and orders their ips numerically', () => {
        renderPage();

        fireEvent.click(screen.getByTestId('table-header-name'));

        // The name of an unnamed client is its IP address, so those rows must
        // come first, in numeric order, ahead of the alphabetical names.
        expect(ipCells()).toEqual(['9.0.0.1', '10.0.0.10', '192.168.1.5']);
    });
});
