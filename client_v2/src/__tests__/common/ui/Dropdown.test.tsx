import { render, screen } from '@solidjs/testing-library';
import { describe, expect, it } from 'vitest';

import { Dropdown } from 'panel/common/ui/Dropdown';

describe('Dropdown trigger hit area', () => {
    it('uses the full padded wrapper as the popover trigger', () => {
        render(() => (
            <Dropdown wrapClass="padded-wrapper" menu={<div>Menu</div>}>
                <span>Trigger label</span>
            </Dropdown>
        ));

        const wrapper = document.querySelector('.padded-wrapper') as HTMLElement;

        expect(wrapper).toHaveAttribute('data-part', 'trigger');
        expect(wrapper).toContainElement(screen.getByText('Trigger label'));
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
});
