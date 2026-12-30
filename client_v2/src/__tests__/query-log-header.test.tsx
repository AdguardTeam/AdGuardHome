import { createEffect, createSignal } from 'solid-js';
import { render, screen, fireEvent, cleanup } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { Header } from 'panel/components/QueryLog/blocks/Header/Header';

vi.mock('panel/common/intl', async () =>
    (await import('panel/__tests__/helpers/copy')).createIntlMock(),
);

const renderHeader = (initialSearch = '') => {
    const [currentSearch, setCurrentSearch] = createSignal(initialSearch);
    const [searchResetToken, setSearchResetToken] = createSignal(0);
    const onSearch = vi.fn();

    render(() => (
        <Header
            currentSearch={currentSearch()}
            searchResetToken={searchResetToken()}
            currentStatus="all"
            currentReason="all"
            isLoading={false}
            onSearch={onSearch}
            onRefresh={vi.fn()}
            onStatusFilterChange={vi.fn()}
            onReasonFilterChange={vi.fn()}
        />
    ));

    return { setCurrentSearch, setSearchResetToken, onSearch };
};

const searchInput = () => screen.getByTestId('query-log-search-input') as HTMLInputElement;

const typeIntoSearch = (value: string) => {
    fireEvent.input(searchInput(), { target: { value } });
};

describe('QueryLog Header search input', () => {
    beforeEach(() => {
        vi.useFakeTimers();
    });

    afterEach(() => {
        vi.useRealTimers();
        cleanup();
    });

    it('keeps the typed text when the submitted value is echoed back', () => {
        const { setCurrentSearch, onSearch } = renderHeader();

        typeIntoSearch('A ');
        vi.advanceTimersByTime(500);

        expect(onSearch).toHaveBeenCalledWith('A');

        setCurrentSearch('A');

        expect(searchInput().value).toBe('A ');
    });

    it('syncs the input when a new route replaces the stored search during mount', () => {
        const [currentSearch, setCurrentSearch] = createSignal('five.ads.example');
        const onSearch = vi.fn();

        render(() => {
            // QueryLog applies the dashboard link in its first effect, before
            // the header has subscribed to changes to the store.
            createEffect(() => setCurrentSearch(''));
            return (
                <Header
                    currentSearch={currentSearch()}
                    currentStatus="blocked"
                    currentReason="FilteredBlackList"
                    isLoading={false}
                    onSearch={onSearch}
                    onRefresh={vi.fn()}
                    onStatusFilterChange={vi.fn()}
                    onReasonFilterChange={vi.fn()}
                />
            );
        });

        expect(searchInput().value).toBe('');
        expect(onSearch).not.toHaveBeenCalled();
    });

    it('applies an external search value', () => {
        const { setCurrentSearch } = renderHeader();

        setCurrentSearch('blocked.example');

        expect(searchInput().value).toBe('blocked.example');
    });

    it('does not replace a new route with a pending search', () => {
        const { setCurrentSearch, onSearch } = renderHeader();

        typeIntoSearch('old.example');
        setCurrentSearch('new.example');
        vi.advanceTimersByTime(500);

        expect(onSearch).not.toHaveBeenCalled();
        expect(searchInput().value).toBe('new.example');
    });

    it('cancels pending typing when navigation keeps the same search', () => {
        const { setSearchResetToken, onSearch } = renderHeader('original.example');

        typeIntoSearch('pending.example');
        setSearchResetToken(1);
        vi.advanceTimersByTime(500);

        expect(onSearch).not.toHaveBeenCalled();
        expect(searchInput().value).toBe('original.example');
    });

    it('keeps new typing pending when an earlier submission is echoed back', () => {
        const { setCurrentSearch, onSearch } = renderHeader();

        typeIntoSearch('alpha');
        vi.advanceTimersByTime(500);
        typeIntoSearch('alphabet');
        setCurrentSearch('alpha');
        vi.advanceTimersByTime(500);

        expect(onSearch).toHaveBeenCalledTimes(2);
        expect(onSearch).toHaveBeenLastCalledWith('alphabet');
    });

    it('applies an external value that repeats an earlier submission', () => {
        const { setCurrentSearch, onSearch } = renderHeader();

        typeIntoSearch('A');
        vi.advanceTimersByTime(500);
        expect(onSearch).toHaveBeenCalledWith('A');

        setCurrentSearch('B');
        expect(searchInput().value).toBe('B');

        setCurrentSearch('A');
        expect(searchInput().value).toBe('A');
    });

    it('cancels the pending search when cleared and stays empty', () => {
        const { setCurrentSearch, onSearch } = renderHeader();

        typeIntoSearch('A');
        fireEvent.click(screen.getByTestId('query-log-search-clear-button'));

        vi.advanceTimersByTime(500);

        expect(onSearch).toHaveBeenCalledTimes(1);
        expect(onSearch).toHaveBeenCalledWith('');

        setCurrentSearch('');
        expect(searchInput().value).toBe('');
    });
});
