import { type JSX, Show, createMemo, createSignal } from 'solid-js';
import cn from 'clsx';
import { Tooltip as ArkTooltip } from '@ark-ui/solid';

import { useIsTouchDevice } from 'panel/hooks/useMediaQuery';
import { useOutsideDismiss } from 'panel/hooks/useOutsideDismiss';

import './Tooltip.pcss';
import s from './Tooltip.module.pcss';

const SHOW_DELAY = 200;
const HIDE_DELAY = 300;
const TOOLTIP_GUTTER = 4;

export const TOOLTIP_POSITIONS = [
    'bottomRight',
    'bottomLeft',
    'topRight',
    'topLeft',
    'top',
] as const;

type Props = {
    content: JSX.Element;
    position?: (typeof TOOLTIP_POSITIONS)[number];
    overlayClass?: string;
    class?: string;
    disabled?: boolean;
    /** Whether the content can receive the pointer, e.g. to follow a link. */
    interactive?: boolean;
    children?: JSX.Element;
    triggerAttrs?: JSX.HTMLAttributes<HTMLDivElement>;
};

export const Tooltip = (props: Props) => {
    const placement = createMemo(
        (): 'top-end' | 'top-start' | 'bottom-end' | 'bottom-start' | 'top' => {
            switch (props.position) {
                case 'topRight':
                    return 'top-end';
                case 'topLeft':
                    return 'top-start';
                case 'bottomRight':
                    return 'bottom-end';
                case 'bottomLeft':
                    return 'bottom-start';
                case 'top':
                    return 'top';
                default:
                    return 'bottom-end';
            }
        },
    );

    const positioning = createMemo(() => ({
        placement: placement(),
        gutter: TOOLTIP_GUTTER,
        flip: true,
    }));

    // Touch-device detection via hover-media query.
    const isTouch = useIsTouchDevice();

    // Managed open-state: hover-driven on desktop, tap-driven on touch.
    const [hoverOpen, setHoverOpen] = createSignal(false);
    const [tapOpen, setTapOpen] = createSignal(false);
    const open = () => hoverOpen() || tapOpen();

    let triggerRef: HTMLDivElement | undefined;
    let contentRef: HTMLDivElement | undefined;

    // On touch devices: tapping outside an open tooltip closes it.
    useOutsideDismiss(
        () => isTouch() && tapOpen(),
        () => setTapOpen(false),
        () => triggerRef,
        () => contentRef,
    );

    // Zag.js Tooltip's "disabled" prop only closes an already-open tooltip
    // when disabled changes to true; it does not prevent opening on hover.
    // Render children without the tooltip wrapper when disabled.
    return (
        <Show
            when={!props.disabled}
            fallback={<div class={cn(props.class, s.wrapper)}>{props.children}</div>}
        >
            <ArkTooltip.Root
                open={open()}
                onOpenChange={(details) => setHoverOpen(details.open)}
                openDelay={SHOW_DELAY}
                closeDelay={HIDE_DELAY}
                interactive={props.interactive ?? true}
                positioning={positioning()}
                closeOnClick={false}
                closeOnPointerDown={false}
                closeOnScroll={false}
                closeOnEscape={false}
            >
                <ArkTooltip.Trigger
                    asChild={(triggerProps) => (
                        <div
                            {...triggerProps}
                            {...props.triggerAttrs}
                            ref={(el) => {
                                triggerRef = el;
                            }}
                            class={cn(props.class, s.wrapper)}
                            onClick={() => {
                                if (isTouch()) {
                                    setTapOpen((v) => !v);
                                }
                            }}
                        >
                            {props.children}
                        </div>
                    )}
                />
                <ArkTooltip.Positioner>
                    <ArkTooltip.Content
                        class={cn(s.overlay, props.overlayClass)}
                        style={{ '--tooltip-gutter': `${TOOLTIP_GUTTER}px` }}
                    >
                        <div
                            ref={(el) => {
                                contentRef = el;
                            }}
                        >
                            {props.content}
                        </div>
                    </ArkTooltip.Content>
                </ArkTooltip.Positioner>
            </ArkTooltip.Root>
        </Show>
    );
};
