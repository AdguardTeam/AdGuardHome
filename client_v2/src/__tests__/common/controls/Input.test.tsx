import { render } from '@solidjs/testing-library';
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
});
