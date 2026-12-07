import { createEffect, on } from 'solid-js';
import {
    createForm,
    getError,
    getValue,
    setError,
    setValue,
    validate,
} from '@modular-forms/solid';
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

export const Form = (props: Props) => {
    const [loginForm, { Form, Field }] = createForm<LoginFormValues>({
        validateOn: 'input',
    });

    createEffect(() => {
        if (loginState.error) {
            setError(loginForm, 'password', intl.getMessage('password_login_error'));
        }
    });

    // modular forms keeps the message a validator returned, so re-run the
    // validators to follow the language signal when it changes.
    createEffect(
        on(
            () => intl.getUILanguage(),
            async () => {
                if (getError(loginForm, 'username')) {
                    await validate(loginForm, 'username', { shouldFocus: false });
                }

                if (!getError(loginForm, 'password')) {
                    return;
                }

                // Revalidating a non-empty password would drop the
                // wrong-password error, so restore it instead.
                if (loginState.error && getValue(loginForm, 'password')) {
                    setError(loginForm, 'password', intl.getMessage('password_login_error'), {
                        shouldFocus: false,
                    });
                    return;
                }

                await validate(loginForm, 'password', { shouldFocus: false });
            },
        ),
    );

    const handleSubmit = (values: LoginFormValues) => {
        props.onSubmit(values);
    };

    return (
        <Form onSubmit={handleSubmit}>
            <div class={theme.auth.group}>
                <Field name="username" validate={validateRequiredValue}>
                    {(field, fieldProps) => (
                        <Input
                            {...fieldProps}
                            id="username"
                            type="text"
                            value={(field.value as string) || ''}
                            label={intl.getMessage('username_label')}
                            placeholder={intl.getMessage('username_placeholder')}
                            errorMessage={field.error as string}
                            autocomplete="username"
                            autocapitalize="none"
                            size="large"
                        />
                    )}
                </Field>
            </div>

            <div class={theme.auth.group}>
                <Field name="password" validate={validateRequiredValue}>
                    {(field, fieldProps) => (
                        <PasswordInput
                            {...fieldProps}
                            id="password"
                            value={(field.value as string) || ''}
                            label={intl.getMessage('password_label')}
                            placeholder={intl.getMessage('password_placeholder')}
                            inputError={field.error as string}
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
