import { describe, it, expect, vi } from 'vitest';
import { render, fireEvent, screen } from '@solidjs/testing-library';

import { RewritesTable } from 'panel/components/FilterLists/blocks/RewritesTable/RewritesTable';

// Two rewrites may share a domain as long as the answers differ, so the domain
// alone cannot identify a row.
const REWRITES = [
    { domain: 'shared.example', answer: '192.168.1.10', enabled: true },
    { domain: 'shared.example', answer: '192.168.1.11', enabled: true },
];

const renderTable = (props?: Partial<Parameters<typeof RewritesTable>[0]>) => {
    const toggleRewrite = vi.fn();
    const editRewrite = vi.fn();
    const deleteRewrite = vi.fn();

    const result = render(() => (
        <RewritesTable
            list={REWRITES}
            processing={false}
            processingAdd={false}
            processingDelete={false}
            processingUpdate={false}
            rewritesEnabled={true}
            addRewritesList={() => {}}
            deleteRewrite={deleteRewrite}
            editRewrite={editRewrite}
            toggleRewrite={toggleRewrite}
            {...props}
        />
    ));

    return { ...result, toggleRewrite, editRewrite, deleteRewrite };
};

describe('RewritesTable', () => {
    it('renders a distinct toggle id for each of two rewrites that share a domain', () => {
        renderTable();

        const ids = screen.getAllByRole('checkbox').map((input) => input.id);

        expect(ids).toHaveLength(2);
        expect(new Set(ids).size).toBe(2);
    });

    it('toggles only the clicked row when two rewrites share a domain', () => {
        const { toggleRewrite } = renderTable();

        const inputs = screen.getAllByRole('checkbox');

        fireEvent.click(inputs[1]);

        expect(toggleRewrite).toHaveBeenCalledTimes(1);
        expect(toggleRewrite).toHaveBeenCalledWith(REWRITES[1]);
    });

    // The row switch input is visually hidden, so users click its label.  A
    // duplicated id makes the label resolve to the first row, so this is the
    // case that pins the reported bug: keep it even if the input click above
    // looks redundant.
    it('toggles the second row through its own label', () => {
        const { toggleRewrite } = renderTable();

        const inputs = screen.getAllByRole('checkbox');
        const secondLabel = inputs[1].closest('label');

        expect(secondLabel).not.toBeNull();

        fireEvent.click(secondLabel as HTMLLabelElement);

        expect(toggleRewrite).toHaveBeenCalledTimes(1);
        expect(toggleRewrite).toHaveBeenCalledWith(REWRITES[1]);
    });

    it('sorts the result column numerically, with domains after ips', () => {
        renderTable({
            list: [
                { domain: 'a.example', answer: '192.168.1.10', enabled: true },
                { domain: 'b.example', answer: '192.168.1.2', enabled: true },
                { domain: 'c.example', answer: 'cname.example', enabled: true },
            ],
        });

        fireEvent.click(screen.getByTestId('table-header-answer'));

        expect(
            screen
                .getAllByText(/^192\.168\.1\.\d+$|^cname\.example$/)
                .map((cell) => cell.textContent),
        ).toEqual(['192.168.1.2', '192.168.1.10', 'cname.example']);
    });

    it('renders a distinct edit and delete test id for each row', () => {
        renderTable();

        expect(
            screen.getByTestId(`edit-rewrite-${REWRITES[0].domain}-${REWRITES[0].answer}`),
        ).toBeInTheDocument();
        expect(
            screen.getByTestId(`edit-rewrite-${REWRITES[1].domain}-${REWRITES[1].answer}`),
        ).toBeInTheDocument();
        expect(
            screen.getByTestId(`delete-rewrite-${REWRITES[0].domain}-${REWRITES[0].answer}`),
        ).toBeInTheDocument();
        expect(
            screen.getByTestId(`delete-rewrite-${REWRITES[1].domain}-${REWRITES[1].answer}`),
        ).toBeInTheDocument();
    });
});
