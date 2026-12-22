import { type JSX, Show, createSignal, createEffect } from 'solid-js';
import cn from 'clsx';

import { Icon } from 'panel/common/ui/Icon';
import intl from 'panel/common/intl';
import theme from 'panel/lib/theme';

import s from './styles.module.pcss';
import { TextareaHighlight } from './TextareaHighlight';

import type { CommentLineToken } from 'panel/helpers/constants';

type TextareaChangeEvent = Event & {
    currentTarget: HTMLTextAreaElement;
    target: HTMLTextAreaElement;
};

export const TEXTAREA_SIZES = ['medium', 'large', 'compact'] as const;

type Props = Omit<
    JSX.TextareaHTMLAttributes<HTMLTextAreaElement>,
    'onChange' | 'onBlur' | 'onInput' | 'onScroll'
> & {
    label?: JSX.Element;
    size?: (typeof TEXTAREA_SIZES)[number];
    errorMessage?: string;
    onCard?: boolean;
    highlightComments?: boolean;
    commentPrefixes?: readonly CommentLineToken[];
    ref?: HTMLTextAreaElement | ((el: HTMLTextAreaElement) => void);
    onChange?: (event: TextareaChangeEvent) => void;
    onInput?: (event: TextareaChangeEvent) => void;
    onBlur?: (event: FocusEvent) => void;
    onScroll?: (
        event: Event & { currentTarget: HTMLTextAreaElement; target: HTMLTextAreaElement },
    ) => void;
    /** Shows the clear (×) button while the field has a value. */
    isClearable?: boolean;
    /** Called after the field has been emptied via the clear button. */
    onClear?: () => void;
    /** Lets the operator drag the field taller. */
    resizable?: boolean;
    'data-testid'?: string;
};

export const Textarea = (props: Props) => {
    let textareaRef: HTMLTextAreaElement | undefined;
    const [currentValue, setCurrentValue] = createSignal('');

    // Sync from external prop changes (e.g. dialog open/close resets);
    // also handles initial value on mount. Runs before browser paint so
    // there is no visible flicker from the empty initial signal.
    createEffect(() => {
        setCurrentValue(props.value as string);
    });

    const highlightEnabled = () => !!props.highlightComments;
    // Without explicit rows the size class bounds the field so long content
    // scrolls inside it instead of stretching the whole dialog.
    const isBoundedBySize = () => props.rows == null;

    // Convert rows to CSS height for the shared scroll container.
    // line-height: 1.3 * font-size: 16px = 20.8px per row.
    // Add 34px for overlay padding (16px × 2) + scrollArea border (1px × 2).
    const LINE_HEIGHT_PX = 20.8;
    const CHROME_PX = 34;
    const scrollAreaStyle = (): JSX.CSSProperties | undefined => {
        if (!highlightEnabled() || props.rows == null) return undefined;
        return { height: `${Number(props.rows) * LINE_HEIGHT_PX + CHROME_PX}px` };
    };

    const setRef = (el: HTMLTextAreaElement) => {
        textareaRef = el;
        if (typeof props.ref === 'function') {
            props.ref(el);
        }
    };

    const showClearButton = () =>
        Boolean(props.isClearable && !props.disabled && !props.readOnly && currentValue());

    const handleClear = () => {
        if (textareaRef) {
            textareaRef.value = '';
            // Keep the controlled `value` prop in sync: consumers read the
            // value off the event target (same contract as Input).
            props.onChange?.({
                target: textareaRef,
                currentTarget: textareaRef,
            } as unknown as TextareaChangeEvent);
        }
        setCurrentValue('');
        props.onClear?.();
    };

    const handleChange = (e: TextareaChangeEvent) => {
        props.onChange?.(e);
    };

    const handleInput = (e: TextareaChangeEvent) => {
        setCurrentValue(e.target.value);
        props.onInput?.(e);
    };

    const handleBlur = (e: FocusEvent) => {
        props.onBlur?.(e);
    };

    const handleScroll = (
        e: Event & { currentTarget: HTMLTextAreaElement; target: HTMLTextAreaElement },
    ) => {
        props.onScroll?.(e);
    };

    const handleScrollAreaClick = (event: MouseEvent) => {
        const target = event.target as HTMLElement;
        if (target.closest('button, a, input, textarea, select, label, [tabindex]')) {
            return;
        }
        textareaRef?.focus();
    };

    return (
        <div class={s.textareaWrapper}>
            <Show when={props.label}>
                <label class={s.label} for={props.id}>
                    {props.label}
                </label>
            </Show>
            <div class={s.fieldWrapper}>
                <Show
                    when={highlightEnabled()}
                    fallback={
                        <textarea
                            class={cn(
                                s.textarea,
                                theme.common.scrollable,
                                props.size && s[props.size],
                                { [s.error]: !!props.errorMessage },
                                { [s.clearable]: showClearButton() },
                                { [s.onCard]: props.onCard },
                                { [s.resizable]: props.resizable },
                                props.class,
                            )}
                            id={props.id}
                            name={props.name}
                            placeholder={props.placeholder}
                            value={props.value as string}
                            cols={props.cols}
                            rows={props.rows}
                            onChange={handleChange}
                            onInput={handleInput}
                            onBlur={handleBlur}
                            onScroll={handleScroll}
                            wrap={props.wrap}
                            maxLength={props.maxLength}
                            disabled={props.disabled}
                            autocapitalize={props.autocapitalize}
                            autocorrect={props.autocorrect ?? 'off'}
                            inputmode={props.inputmode}
                            spellcheck={props.spellcheck ?? false}
                            data-testid={props['data-testid']}
                            ref={(el: HTMLTextAreaElement) => setRef(el)}
                        />
                    }
                >
                    <div
                        class={cn(
                            s.scrollArea,
                            theme.common.scrollable,
                            props.size && s[props.size],
                            {
                                [s.error]: !!props.errorMessage,
                                [s.onCard]: props.onCard,
                                [s.bounded]: isBoundedBySize(),
                                [s.resizable]: props.resizable,
                            },
                        )}
                        style={scrollAreaStyle()}
                        onClick={handleScrollAreaClick}
                    >
                        <div class={s.contentWrapper}>
                            <TextareaHighlight
                                value={currentValue}
                                commentPrefixes={props.commentPrefixes}
                            />
                            <textarea
                                class={cn(s.transparentText, props.class)}
                                id={props.id}
                                name={props.name}
                                placeholder={props.placeholder}
                                value={props.value as string}
                                cols={props.cols}
                                onChange={handleChange}
                                onInput={handleInput}
                                onBlur={handleBlur}
                                onScroll={handleScroll}
                                wrap={props.wrap}
                                maxLength={props.maxLength}
                                disabled={props.disabled}
                                autocapitalize={props.autocapitalize}
                                autocorrect={props.autocorrect ?? 'off'}
                                inputmode={props.inputmode}
                                spellcheck={props.spellcheck ?? false}
                                data-testid={props['data-testid']}
                                ref={(el: HTMLTextAreaElement) => setRef(el)}
                            />
                        </div>
                    </div>
                </Show>
                <Show when={showClearButton()}>
                    <button
                        type="button"
                        class={s.clearButton}
                        aria-label={intl.getMessage('aria_clear_input')}
                        data-testid="textarea-clear-button"
                        onMouseDown={(event) => event.preventDefault()}
                        onClick={handleClear}
                    >
                        <Icon icon="cross" />
                    </button>
                </Show>
            </div>
            <Show when={props.errorMessage}>
                <div
                    class={s.errorMessage}
                    data-testid={props['data-testid'] ? `${props['data-testid']}-error` : undefined}
                >
                    {props.errorMessage}
                </div>
            </Show>
        </div>
    );
};
