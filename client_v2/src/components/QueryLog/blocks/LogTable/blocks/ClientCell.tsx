import { Show } from 'solid-js';
import cn from 'clsx';

import { Icon } from 'panel/common/ui/Icon';
import theme from 'panel/lib/theme';
import { getClientDisplayName, getClientLocation } from 'panel/components/QueryLog/helpers';
import type { AutoClient, Client } from 'panel/initialState';
import type { NormalizedQueryLogItem } from 'panel/helpers/helpers';

import s from '../LogTable.module.pcss';

type Props = {
    onSearchSelect: (value: string) => (event: MouseEvent) => void;
    row: NormalizedQueryLogItem;
    clients?: Client[];
    autoClients?: AutoClient[];
};

export const ClientCell = (props: Props) => {
    const displayName = () =>
        getClientDisplayName(props.row, props.clients, props.autoClients);
    const showAddress = () => displayName() !== props.row.client;
    const clientLocation = () => getClientLocation(props.row.client_info?.whois);

    return (
        <div class={s.clientCell} data-testid="query-log-client-cell">
            <div class={s.clientPrimary}>
                <button
                    type="button"
                    class={cn(s.clientButtonPlain, s.clientPrimaryText, theme.text.t3)}
                    title={displayName()}
                    onClick={(e) => {
                        e.stopPropagation();
                        props.onSearchSelect(displayName())(e);
                    }}
                >
                    {displayName()}
                </button>
            </div>
            <div class={s.clientSecondary}>
                <Show when={showAddress()}>
                    <button
                        type="button"
                        class={cn(s.clientButtonPlain, s.clientSecondaryText, theme.text.t4)}
                        title={props.row.client}
                        onClick={(e) => props.onSearchSelect(props.row.client)(e)}
                    >
                        {props.row.client}
                    </button>
                </Show>

                <Show when={showAddress() && clientLocation()}>
                    <span class={s.clientLocationDivider} />
                </Show>

                <Show when={clientLocation()}>
                    <span class={s.clientLocation} title={clientLocation()}>
                        <Icon icon="location" class={s.clientLocationIcon} />
                        <span class={cn(s.clientLocationText, theme.text.t4)}>
                            {clientLocation()}
                        </span>
                    </span>
                </Show>
            </div>
        </div>
    );
};
