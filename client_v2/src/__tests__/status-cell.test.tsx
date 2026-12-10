import { render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { StatusCell } from 'panel/components/QueryLog/blocks/LogTable/blocks/StatusCell';
import { FILTERED_STATUS } from 'panel/helpers/constants';
import type { NormalizedQueryLogItem } from 'panel/helpers/helpers';
import { copyInDom } from 'panel/__tests__/helpers/copy';

vi.mock('panel/common/intl', async () =>
    (await import('panel/__tests__/helpers/copy')).createIntlMock(),
);

const makeRow = (overrides: Partial<NormalizedQueryLogItem> = {}): NormalizedQueryLogItem => ({
    time: '2026-12-07T13:53:14Z',
    domain: 'diag.meethue.com',
    unicodeName: 'diag.meethue.com',
    type: 'A',
    response: [{ value: '0.0.0.0', type: 'A', ttl: 10 }],
    client: '127.0.0.1',
    client_info: null,
    rules: [{ filter_list_id: 42, text: '||diagnostics.huedatastore.com^' }],
    originalResponse: [{ value: 'diagnostics.huedatastore.com.', type: 'CNAME', ttl: 300 }],
    elapsedMs: '17',
    tracker: null,
    ...overrides,
});

describe('QueryLog StatusCell', () => {
    afterEach(() => {
        vi.restoreAllMocks();
    });

    it('renders a CNAME block as blocked although the upstream answer is kept', () => {
        render(() => <StatusCell row={makeRow({ reason: FILTERED_STATUS.FILTERED_BLACK_LIST })} />);

        expect(screen.getByText(copyInDom('query_log_blocked'))).toBeInTheDocument();
        expect(screen.queryByText(copyInDom('query_log_rewritten'))).not.toBeInTheDocument();
    });

    it('renders a DNS rewrite as rewritten', () => {
        render(() => (
            <StatusCell
                row={makeRow({
                    reason: FILTERED_STATUS.REWRITE,
                    originalResponse: [{ value: '203.0.113.10', type: 'A', ttl: 300 }],
                })}
            />
        ));

        expect(screen.getByText(copyInDom('query_log_rewritten'))).toBeInTheDocument();
    });
});
