import { render, screen } from '@solidjs/testing-library';
import { HashRouter, Route } from '@solidjs/router';
import { describe, expect, it, beforeEach } from 'vitest';

import { TopClients } from 'panel/components/Dashboard/blocks/TopClients';
import { copyInDom } from 'panel/__tests__/helpers/copy';
import { mockMatchMedia } from 'panel/__tests__/helpers/matchMedia';

const renderCard = () =>
    render(() => (
        <HashRouter>
            <Route
                path="/"
                component={() => (
                    <TopClients
                        topClients={[
                            { name: 'phoneamber', count: 5, info: { name: 'phone-amber' } },
                            { name: '192.168.0.10', count: 4, info: { name: 'plex' } },
                            { name: '10.0.0.1', count: 3 },
                        ]}
                        numDnsQueries={100}
                    />
                )}
            />
        </HashRouter>
    ));

describe('Dashboard top clients display priority', () => {
    beforeEach(() => {
        mockMatchMedia(false);
    });

    it('shows the client name before the identifier', () => {
        renderCard();

        expect(screen.getAllByTestId('top-client-name').map((el) => el.textContent)).toEqual([
            'phone-amber',
            'plex',
            '10.0.0.1',
        ]);
        expect(screen.getAllByTestId('top-client-identifier').map((el) => el.textContent)).toEqual([
            'phoneamber',
            '192.168.0.10',
            copyInDom('not_available'),
        ]);
    });
});
