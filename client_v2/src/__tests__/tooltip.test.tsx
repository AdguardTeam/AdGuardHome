import { describe, it, expect, vi, beforeEach, afterEach, beforeAll } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@solidjs/testing-library';

import { Tooltip } from 'panel/common/ui/Tooltip';
import { copy } from 'panel/__tests__/helpers/copy';
import { mockMatchMedia } from 'panel/__tests__/helpers/matchMedia';

// jsdom lacks ResizeObserver, which floating-ui (used by Zag positioning) needs.
beforeAll(() => {
    if (!global.ResizeObserver) {
        global.ResizeObserver = class {
            observe() {}
            unobserve() {}
            disconnect() {}
        };
    }
});

describe('Tooltip', () => {
    beforeEach(() => {
        // Matches the global default from src/__tests__/setup.ts: no query
        // matches, so the tooltip behaves as on a desktop.
        mockMatchMedia(false);
    });

    afterEach(() => {
        // Clean up any remaining fake timers between tests.
        vi.useRealTimers();
    });

    // ---- general rendering ----

    it('renders children', () => {
        render(() => (
            <Tooltip content="Help text">
                <span>Trigger</span>
            </Tooltip>
        ));
        expect(screen.getByText('Trigger')).toBeInTheDocument();
    });

    it('renders content element (hidden when closed)', () => {
        render(() => (
            <Tooltip content="Help text">
                <span>Trigger</span>
            </Tooltip>
        ));
        const content = screen.getByText('Help text');
        expect(content).toBeInTheDocument();
        expect(content.closest('[hidden]')).toBeTruthy();
    });

    it('renders without tooltip wrapper when disabled', () => {
        const { container } = render(() => (
            <Tooltip content="Help text" disabled>
                <span>Trigger</span>
            </Tooltip>
        ));
        expect(screen.getByText('Trigger')).toBeInTheDocument();
        expect(container.querySelector('[data-scope="tooltip"]')).toBeNull();
    });

    it('applies custom class to the trigger wrapper', () => {
        const { container } = render(() => (
            <Tooltip content="Help text" class="my-custom-class">
                <span>Trigger</span>
            </Tooltip>
        ));
        const trigger = container.querySelector('[data-part="trigger"]');
        expect(trigger?.className).toContain('my-custom-class');
    });

    it('applies triggerAttrs to the trigger element', () => {
        const { container } = render(() => (
            <Tooltip
                content="Help text"
                triggerAttrs={{ tabindex: 0, 'aria-label': copy('aria_more_info') }}
            >
                <span>Trigger</span>
            </Tooltip>
        ));
        const trigger = container.querySelector('[data-part="trigger"]');
        expect(trigger).toHaveAttribute('tabindex', '0');
        expect(trigger).toHaveAttribute('aria-label', copy('aria_more_info'));
    });

    it('applies overlayClass to the content', () => {
        render(() => (
            <Tooltip content="Help text" overlayClass="custom-overlay">
                <span>Trigger</span>
            </Tooltip>
        ));
        const content = screen.getByText('Help text').closest('[data-part="content"]');
        expect(content?.className).toContain('custom-overlay');
    });

    it('makes the content receive the pointer by default', () => {
        render(() => (
            <Tooltip content="Help text">
                <span>Trigger</span>
            </Tooltip>
        ));

        const content = screen.getByText('Help text').closest(
            '[data-part="content"]',
        ) as HTMLElement;

        expect(content.style.pointerEvents).toBe('auto');
    });

    it('makes the content transparent to the pointer when non-interactive', () => {
        render(() => (
            <Tooltip content="Help text" interactive={false}>
                <span>Trigger</span>
            </Tooltip>
        ));

        const content = screen.getByText('Help text').closest(
            '[data-part="content"]',
        ) as HTMLElement;

        expect(content.style.pointerEvents).toBe('none');
    });

    // ---- desktop hover (default matchMedia mock → (hover: none) = false) ----

    it('opens on hover after open delay on desktop', async () => {
        render(() => (
            <Tooltip content="Tooltip text">
                <span>Hover me</span>
            </Tooltip>
        ));

        const triggerEl = screen.getByText('Hover me').closest('[data-part="trigger"]')!;
        const content = screen.getByText('Tooltip text').closest('[data-part="content"]')!;

        expect(content.hasAttribute('hidden')).toBe(true);

        fireEvent.pointerOver(triggerEl, { pointerType: 'mouse' });

        // SHOW_DELAY is 200 ms; use generous timeout (real timers, ~200 ms actual).
        await waitFor(
            () => {
                expect(content.hasAttribute('hidden')).toBe(false);
            },
            { timeout: 1000 },
        );
    });

    it('closes on pointer leave after close delay on desktop', async () => {
        render(() => (
            <Tooltip content="Tooltip text">
                <span>Hover me</span>
            </Tooltip>
        ));

        const triggerEl = screen.getByText('Hover me').closest('[data-part="trigger"]')!;
        const content = screen.getByText('Tooltip text').closest('[data-part="content"]')!;

        // Open via hover.
        fireEvent.pointerOver(triggerEl, { pointerType: 'mouse' });
        await waitFor(
            () => {
                expect(content.hasAttribute('hidden')).toBe(false);
            },
            { timeout: 1000 },
        );

        // Leave → closes after HIDE_DELAY (300 ms).
        // pointerleave does NOT bubble, so fire on the trigger element itself.
        fireEvent.pointerLeave(triggerEl);
        await waitFor(
            () => {
                expect(content.hasAttribute('hidden')).toBe(true);
            },
            { timeout: 1000 },
        );
    });

    // ---- touch (override matchMedia to report (hover: none) = true) ----

    describe('touch device', () => {
        beforeEach(() => {
            mockMatchMedia((query) => query === '(hover: none)');
        });

        it('opens on click (tap)', async () => {
            render(() => (
                <Tooltip content="Touch help">
                    <span>Tap me</span>
                </Tooltip>
            ));

            const trigger = screen.getByText('Tap me');
            const content = screen.getByText('Touch help').closest('[data-part="content"]')!;

            expect(content.hasAttribute('hidden')).toBe(true);

            fireEvent.click(trigger);

            await waitFor(() => {
                expect(content.hasAttribute('hidden')).toBe(false);
            });
        });

        it('does not close on second click (close is outside-tap only)', async () => {
            render(() => (
                <Tooltip content="Touch help">
                    <span>Tap me</span>
                </Tooltip>
            ));

            const trigger = screen.getByText('Tap me');
            const content = screen.getByText('Touch help').closest('[data-part="content"]')!;

            // Open.
            fireEvent.click(trigger);
            await waitFor(() => {
                expect(content.hasAttribute('hidden')).toBe(false);
            });

            // Second tap on trigger — stays open (no toggle).
            fireEvent.click(trigger);
            expect(content.hasAttribute('hidden')).toBe(false);

            // Outside tap closes.
            fireEvent.pointerDown(document.body);
            await waitFor(() => {
                expect(content.hasAttribute('hidden')).toBe(true);
            });
        });

        it('closes when tapping outside (document pointerdown)', async () => {
            render(() => (
                <Tooltip content="Touch help">
                    <span>Tap me</span>
                </Tooltip>
            ));

            const trigger = screen.getByText('Tap me');
            const content = screen.getByText('Touch help').closest('[data-part="content"]')!;

            // Open.
            fireEvent.click(trigger);
            await waitFor(() => {
                expect(content.hasAttribute('hidden')).toBe(false);
            });

            // Tap on document.body (outside both trigger and content).
            fireEvent.pointerDown(document.body);
            await waitFor(() => {
                expect(content.hasAttribute('hidden')).toBe(true);
            });
        });

        it('does NOT close when tapping inside open content (interactive)', async () => {
            render(() => (
                <Tooltip content={<a href="#">Link inside</a>}>
                    <span>Tap me</span>
                </Tooltip>
            ));

            const trigger = screen.getByText('Tap me');

            // Open via tap.
            fireEvent.click(trigger);

            const contentEl = screen.getByText('Link inside').closest('[data-part="content"]')!;
            await waitFor(
                () => {
                    expect(contentEl.hasAttribute('hidden')).toBe(false);
                },
                { timeout: 1000 },
            );

            // Tap on the link inside the open content.
            fireEvent.pointerDown(screen.getByText('Link inside'));
            // The presence machine hides the content in a requestAnimationFrame.
            await new Promise<void>((r) => {
                requestAnimationFrame(() => setTimeout(r, 0));
            });
            // Should stay open.
            expect(contentEl.hasAttribute('hidden')).toBe(false);

            // A tap outside still closes it.
            fireEvent.pointerDown(document.body);
            await waitFor(() => {
                expect(contentEl.hasAttribute('hidden')).toBe(true);
            });
        });
    });
});
