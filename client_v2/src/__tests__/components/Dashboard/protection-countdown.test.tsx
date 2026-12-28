import { render, screen } from '@solidjs/testing-library';
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';

import { ONE_SECOND_IN_MS } from 'panel/helpers/constants';

const mocks = vi.hoisted(() => ({
    setProtection: vi.fn(),
}));

vi.mock('panel/api/generated', () => ({
    getStatusUrl: () => 'control/status',
    setProtection: mocks.setProtection,
    clientsStatus: vi.fn().mockResolvedValue({}),
}));

vi.mock('panel/stores/stats', () => ({
    statsState: { interval: 0, statsInitialized: false },
    getStats: vi.fn(),
    getStatsConfig: vi.fn(),
    enableStatistics: vi.fn(),
}));

vi.mock('panel/stores/access', () => ({
    accessState: { processing: false },
    getAccessList: vi.fn(),
}));

vi.mock('panel/components/Dashboard/blocks/Header/Header', () => ({
    Header: (props: { protectionEnabled: boolean; remainingTime: number | null }) => (
        <div>
            <span data-testid="protection">{props.protectionEnabled ? 'on' : 'off'}</span>
            <span data-testid="remaining">{props.remainingTime}</span>
        </div>
    ),
    getPeriodLabel: (interval: number) => `period:${interval}`,
}));

import { Dashboard } from 'panel/components/Dashboard/Dashboard';
import { getTimerStatus, stopStatusChecks, toggleProtection } from 'panel/stores/dashboard';

const PAUSE = 59 * ONE_SECOND_IN_MS;

const remaining = () => screen.getByTestId('remaining').textContent;

const protection = () => screen.getByTestId('protection').textContent;

const mockServerStatus = (enabled: boolean, duration: number) => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(
        async () =>
            new Response(
                JSON.stringify({
                    running: true,
                    protection_enabled: enabled,
                    protection_disabled_duration: duration,
                }),
                { status: 200 },
            ),
    );
};

describe('Dashboard protection countdown', () => {
    beforeEach(async () => {
        vi.useFakeTimers();
        vi.clearAllMocks();
        mocks.setProtection.mockResolvedValue(undefined);

        mockServerStatus(true, 0);
        getTimerStatus();
        await vi.advanceTimersByTimeAsync(0);

        render(() => <Dashboard />);
        await toggleProtection(PAUSE);
        expect(mocks.setProtection).toHaveBeenCalledWith({ enabled: false, duration: PAUSE });
        mocks.setProtection.mockClear();
    });

    afterEach(() => {
        stopStatusChecks();
        vi.useRealTimers();
        vi.restoreAllMocks();
    });

    it('stops when protection is on again and leaves it on', async () => {
        await vi.advanceTimersByTimeAsync(10 * ONE_SECOND_IN_MS);
        expect(remaining()).toBe(String(PAUSE - 10 * ONE_SECOND_IN_MS));

        // Returning to the tab reads the status: protection was turned on in
        // another tab.
        getTimerStatus();
        await vi.advanceTimersByTimeAsync(0);
        expect(protection()).toBe('on');
        expect(remaining()).toBe('');

        await vi.advanceTimersByTimeAsync(PAUSE);
        expect(mocks.setProtection).not.toHaveBeenCalled();
        expect(protection()).toBe('on');
    });

    it('continues from the time the server reports', async () => {
        mockServerStatus(false, 5 * ONE_SECOND_IN_MS);
        getTimerStatus();
        await vi.advanceTimersByTimeAsync(0);

        expect(protection()).toBe('off');
        expect(remaining()).toBe(String(5 * ONE_SECOND_IN_MS));
    });

    it('reads the status at the end instead of changing protection', async () => {
        await vi.advanceTimersByTimeAsync(PAUSE);

        expect(remaining()).toBe('');
        expect(protection()).toBe('on');
        expect(mocks.setProtection).not.toHaveBeenCalled();
    });
});
