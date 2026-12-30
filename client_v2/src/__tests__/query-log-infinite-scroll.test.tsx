import { createSignal } from 'solid-js';
import { render, screen } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { InfiniteScrollTrigger } from 'panel/components/QueryLog/blocks/InfiniteScrollTrigger';

const renderNearEnd = () => {
    const [loading, setLoading] = createSignal(false);
    const [token, setToken] = createSignal('initial');
    const onLoadMore = vi.fn(() => setLoading(true));

    render(() => (
        <InfiniteScrollTrigger
            hasMore
            loading={loading()}
            disabled={loading()}
            resetToken={token()}
            onLoadMore={onLoadMore}
        />
    ));

    const trigger = screen.getByTestId('query-log-infinite-scroll-trigger');
    vi.spyOn(trigger, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 100, 100, 1));
    return { onLoadMore, setLoading, setToken };
};

describe('QueryLog infinite scroll', () => {
    beforeEach(() => {
        vi.useFakeTimers();
    });

    afterEach(() => {
        vi.useRealTimers();
    });

    it('does not request the same page every frame when loading fails', () => {
        const { onLoadMore, setLoading } = renderNearEnd();

        for (let frame = 0; frame < 10; frame += 1) {
            vi.advanceTimersToNextFrame();
            setLoading(false);
        }

        expect(onLoadMore).toHaveBeenCalledTimes(1);

        window.dispatchEvent(new Event('scroll'));
        vi.advanceTimersToNextFrame();
        expect(onLoadMore).toHaveBeenCalledTimes(2);
    });

    it('continues automatically after progress while the trigger is still visible', () => {
        const { onLoadMore, setLoading, setToken } = renderNearEnd();

        vi.advanceTimersToNextFrame();
        setToken('next');
        vi.advanceTimersToNextFrame();
        expect(onLoadMore).toHaveBeenCalledTimes(1);
        setLoading(false);
        vi.advanceTimersToNextFrame();

        expect(onLoadMore).toHaveBeenCalledTimes(2);
    });
});
