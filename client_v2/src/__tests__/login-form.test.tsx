import { fireEvent, render, waitFor, within } from '@solidjs/testing-library';
import { afterEach, describe, expect, it } from 'vitest';

import { copy } from 'panel/__tests__/helpers/copy';
import intl from 'panel/common/intl';
import { Form } from 'panel/login/Login/Form';

/**
 * Renders the form and returns the class list of the wrapper around the field
 * with `id`.
 */
const renderForm = () => {
    const { container } = render(() => <Form onSubmit={() => {}} />);

    return (id: string) => container.querySelector(`#${id}`)?.parentElement?.className ?? '';
};

const renderFormElement = () => {
    const { container } = render(() => <Form onSubmit={() => {}} />);

    return container.querySelector('form') as HTMLFormElement;
};

const submitEmptyForm = (form: HTMLFormElement) => {
    fireEvent.submit(form);
};

afterEach(async () => {
    await intl.changeLanguage('en');
});

describe('Login form fields', () => {
    it('uses the page surface instead of the on-card styling', () => {
        const fieldClass = renderForm();

        expect(fieldClass('username')).not.toContain('onCard');
        expect(fieldClass('password')).not.toContain('onCard');
    });

    it('disables spellcheck and browser text aids on the username field', () => {
        renderForm();

        const username = document.querySelector('#username');

        expect(username).toHaveAttribute('spellcheck', 'false');
        expect(username).toHaveAttribute('autocorrect', 'off');
        expect(username).toHaveAttribute('autocapitalize', 'none');
    });

    it('treats a whitespace-only username as empty', async () => {
        const form = renderFormElement();
        const username = form.querySelector('#username') as HTMLInputElement;

        fireEvent.input(username, { target: { value: '   ' } });

        await waitFor(() => {
            expect(form.textContent).toContain(copy('form_error_required'));
        });
    });

    it('translates a required-field error that is already displayed', async () => {
        await intl.changeLanguage('en');
        const form = renderFormElement();

        submitEmptyForm(form);
        await waitFor(() => {
            expect(within(form).getAllByText(copy('form_error_required'))).toHaveLength(2);
        });

        await intl.changeLanguage('ru');

        const translated = intl.getMessage('form_error_required');
        expect(translated).not.toBe(copy('form_error_required'));

        await waitFor(() => {
            expect(within(form).getAllByText(translated)).toHaveLength(2);
            expect(within(form).queryByText(copy('form_error_required'))).not.toBeInTheDocument();
        });
    });

    it('shows the required-field error in the active language', async () => {
        const form = renderFormElement();

        // The form mounts with the base locale; the active locale arrives later.
        await intl.changeLanguage('ru');
        submitEmptyForm(form);

        const localizedMessage = intl.getMessage('form_error_required');
        expect(localizedMessage).not.toBe(copy('form_error_required'));

        await waitFor(() => {
            expect(form.textContent).toContain(localizedMessage);
        });
        expect(form.textContent).not.toContain(copy('form_error_required'));
    });
});
