const INTERACTIVE_SELECTOR = 'button, a, input, textarea, select, label, [tabindex]';

/**
 * Focus a form control when the user clicks a non-interactive wrapper area.
 *
 * The guard ignores clicks on interactive descendants inside the wrapper. It
 * also ignores matches on ancestor elements outside the wrapper, such as a
 * dialog content element with `tabindex="-1"`.
 */
export const focusOnWrapperClick = (
    event: MouseEvent,
    control: HTMLElement | undefined,
) => {
    const wrapper = event.currentTarget as HTMLElement;
    const interactive = (event.target as Element).closest(INTERACTIVE_SELECTOR);
    if (interactive && wrapper.contains(interactive)) {
        return;
    }
    control?.focus();
};
