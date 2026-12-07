import { createEffect } from 'solid-js';
import { createForm, setError, setValue } from '@modular-forms/solid';
import { Input } from 'panel/common/controls/Input';
import { Button } from 'panel/common/ui/Button';
import { HTML_PAGES } from 'panel/helpers/constants';
import intl from 'panel/common/intl';
import theme from 'panel/lib/theme';
import { PasswordInput } from 'panel/common/controls/Input/PasswordInput';
import { validateRequiredValue } from 'panel/helpers/validators';
import { loginState } from 'panel/stores/login';

export type LoginFormValues = {
    username: string;
    password: string;
};

type Props = {
    onSubmit: (data: LoginFormValues) => void;
};

// Store error keys and resolve them while rendering: a message resolved by a
// validator keeps the language that was active when the field was validated.
const validateLoginRequired = (value?: string) =>
    validateRequiredValue(value) ? 'form_error_required' : undefined;

const resolveLoginError = (error?: string) => {
    switch (error) {
        case 'form_error_required':
            return intl.getMessage('form_error_required');
        case 'password_login_error':
            return intl.getMessage('password_login_error');
        default:
            return error;
    }
};

export const Form = (props: Props) => {
    const [loginForm, { Form, Field }] = createForm<LoginFormValues>({
        validateOn: 'input',
    });

    createEffect(() => {
        if (loginState.error) {
            setError(loginForm, 'password', 'password_login_error');
        }
    });

    const handleSubmit = (values: LoginFormValues) => {
        props.onSubmit(values);
    };

    return (
        <Form onSubmit={handleSubmit}>
            <div class={theme.auth.group}>
                <Field name="username" validate={validateLoginRequired}>
                    {(field, fieldProps) => (
                        <Input
                            {...fieldProps}
                            id="username"
                            type="text"
                            value={(field.value as string) || ''}
                            label={intl.getMessage('username_label')}
                            placeholder={intl.getMessage('username_placeholder')}
                            errorMessage={resolveLoginError(field.error)}
                            autocomplete="username"
                            autocapitalize="none"
                            size="large"
                        />
                    )}
                </Field>
            </div>

            <div class={theme.auth.group}>
                <Field name="password" validate={validateLoginRequired}>
                    {(field, fieldProps) => (
                        <PasswordInput
                            {...fieldProps}
                            id="password"
                            value={(field.value as string) || ''}
                            label={intl.getMessage('password_label')}
                            placeholder={intl.getMessage('password_placeholder')}
                            inputError={resolveLoginError(field.error)}
                            autocomplete="current-password"
                            onChange={(value: string) => setValue(loginForm, 'password', value)}
                            size="large"
                        />
                    )}
                </Field>
            </div>

            <div class={theme.auth.footer}>
                <div class={theme.auth.footerRow}>
                    <Button
                        class={theme.auth.footerButton}
                        id="sign_in"
                        type="submit"
                        variant="primary"
                        size="small"
                        disabled={loginState.processingLogin}
                    >
                        {intl.getMessage('login')}
                    </Button>

                    <a href={HTML_PAGES.FORGOT_PASSWORD} class={theme.auth.footerLink}>
                        {intl.getMessage('forgot_password')}
                    </a>
                </div>
            </div>
        </Form>
    );
};
