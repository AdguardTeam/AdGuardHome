import { fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { describe, expect, it } from 'vitest';

import { Dropdown } from 'panel/common/ui/Dropdown';

describe('Dropdown trigger hit area', () => {
    it('opens the menu when the padded wrapper is clicked', async () => {
        render(() => (
            <Dropdown wrapClass="padded-wrapper" menu={<div>Menu</div>}>
                <span>Trigger label</span>
            </Dropdown>
        ));

        const wrapper = document.querySelector('.padded-wrapper') as HTMLElement;

        expect(wrapper).toHaveAttribute('data-part', 'trigger');
        expect(wrapper).toContainElement(screen.getByText('Trigger label'));

        fireEvent.click(wrapper);

        await waitFor(() => expect(screen.getByRole('dialog')).toBeVisible());
        expect(screen.getByText('Menu')).toBeVisible();
    });

    it('keeps the inner trigger layout wrapper inside the clickable wrapper', () => {
        render(() => (
            <Dropdown wrapClass="padded-wrapper" childrenClass="trigger-content" menu={<div>Menu</div>}>
                <span>Trigger label</span>
            </Dropdown>
        ));

        const wrapper = document.querySelector('.padded-wrapper') as HTMLElement;
        const content = document.querySelector('.trigger-content') as HTMLElement;

        expect(wrapper).toContainElement(content);
    });

    it('does not open the menu when the padded wrapper is clicked while disabled', async () => {
        render(() => (
            <Dropdown wrapClass="padded-wrapper" menu={<div>Menu</div>} disabled>
                <span>Trigger label</span>
            </Dropdown>
        ));

        const wrapper = document.querySelector('.padded-wrapper') as HTMLElement;

        fireEvent.click(wrapper);

        await new Promise((resolve) => setTimeout(resolve, 50));

        expect(wrapper).toHaveAttribute('aria-expanded', 'false');
        expect(screen.getByText('Menu')).not.toBeVisible();
        expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    });
});
