import { render, fireEvent } from '@solidjs/testing-library';
import { describe, expect, it } from 'vitest';
import { Input } from 'panel/common/controls/Input';

describe('Input — spellcheck', () => {
    it('disables spellcheck and autocorrect by default', () => {
        const { container } = render(() => <Input />);
        const input = container.querySelector('input');

        expect(input).toHaveAttribute('spellcheck', 'false');
        expect(input).toHaveAttribute('autocorrect', 'off');
    });

    it('lets a field override the defaults', () => {
        const { container } = render(() => <Input spellcheck={true} autocorrect="on" />);
        const input = container.querySelector('input');

        expect(input).toHaveAttribute('spellcheck', 'true');
        expect(input).toHaveAttribute('autocorrect', 'on');
    });

    it('forwards autocapitalize and inputmode', () => {
        const { container } = render(() => (
            <Input autocapitalize="none" inputmode="numeric" />
        ));
        const input = container.querySelector('input');

        expect(input).toHaveAttribute('autocapitalize', 'none');
        expect(input).toHaveAttribute('inputmode', 'numeric');
    });

    it('focuses the input when the field wrapper is clicked', () => {
        const { container } = render(() => (
            <Input prefixIcon={<span data-testid="prefix-icon" />} />
        ));
        const wrapper = container.querySelector('[class*="inputWrapper"]') as HTMLElement;
        const input = container.querySelector('input') as HTMLInputElement;

        fireEvent.click(wrapper);

        expect(input).toHaveFocus();
    });

    it('focuses the input when a focusable ancestor wraps the field', () => {
        const { container } = render(() => (
            <div tabIndex={-1}>
                <Input prefixIcon={<span data-testid="prefix-icon" />} />
            </div>
        ));
        const wrapper = container.querySelector('[class*="inputWrapper"]') as HTMLElement;
        const input = container.querySelector('input') as HTMLInputElement;

        fireEvent.click(wrapper);

        expect(input).toHaveFocus();
    });

    it('focuses the input when the prefix icon is clicked', () => {
        const { container } = render(() => (
            <Input prefixIcon={<span data-testid="prefix-icon" />} />
        ));
        const input = container.querySelector('input') as HTMLInputElement;

        fireEvent.click(container.querySelector('[data-testid="prefix-icon"]') as HTMLElement);

        expect(input).toHaveFocus();
    });
});
