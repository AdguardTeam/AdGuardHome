import { createEffect, onMount, onCleanup, Show } from 'solid-js';
import { HashRouter, Route, Navigate, useMatch } from '@solidjs/router';

import { Sidebar } from 'panel/common/ui/Sidebar';
import { Icons } from 'panel/common/ui/Icons';
import { Footer } from 'panel/common/ui/Footer';
import { Header } from 'panel/common/ui/Header';
import { Banners } from 'panel/common/ui/Banners';
import { Settings } from 'panel/components/Settings';
import intl, { LocalesType } from 'panel/common/intl';
import { Encryption } from 'panel/components/Encryption';
import { Blocklists } from 'panel/components/FilterLists/Blocklists';
import { LOCAL_STORAGE_KEYS, LocalStorageHelper } from 'panel/helpers/localStorageHelper';

import { Allowlists } from 'panel/components/FilterLists/Allowlists';
import { DNSRewrites } from 'panel/components/FilterLists/DNSRewrites';
import { SetupGuide } from 'panel/components/SetupGuide';
import { Dashboard } from 'panel/components/Dashboard';
import { Dhcp } from 'panel/components/Dhcp';
import { LeasesPage } from 'panel/components/Dhcp/LeasesPage';
import { QueryLog } from 'panel/components/QueryLog';
import { Toasts } from 'panel/components/Toasts';
import { THEMES } from '../../helpers/constants';
import { getTheme, setHtmlLangAttr, setUITheme } from '../../helpers/helpers';
import {
    getDnsStatus,
    getProfileData,
    getTimerStatus,
    dashboardState,
    stopStatusChecks,
} from '../../stores/dashboard';
import { StatusError } from './blocks/StatusError/StatusError';

import s from './styles.module.pcss';
import { DnsSettings } from '../DnsSettings';
import { PrivateReverse } from '../DnsSettings/PrivateReverse';
import { UserRules } from '../UserRules';
import { BlockedServices } from '../BlockedServices';
import { Clients } from '../Clients/Clients';
import { InactivitySchedule } from '../BlockedServices/InactivitySchedule';
import { AddClient } from '../Clients/AddClient';
import { Protection } from '../Clients/AddClient/blocks/Protection/Protection';
import { ClientBlockedServices } from '../Clients/AddClient/blocks/ClientBlockedServices';
import { ClientSchedule } from '../Clients/AddClient/blocks/ClientSchedule';
import { Paths } from '../Routes/Paths';
import {
    TopClientsPage,
    TopQueriedDomainsPage,
    TopBlockedDomainsPage,
    TopUpstreamsPage,
    UpstreamAvgTimePage,
} from '../Stats';

const SetupGuideRoute = () => <SetupGuide />;
const BlockedServicesRoute = () => <BlockedServices />;
const InactivityScheduleRoute = () => <InactivitySchedule />;
const ClientScheduleRoute = () => <ClientSchedule />;
const ClientBlockedServicesRoute = () => <ClientBlockedServices />;
const ProtectionRoute = () => <Protection />;
const AddClientRoute = () => <AddClient />;

const RootFooter = () => {
    const isQueryLog = useMatch(() => Paths.Logs);

    return (
        <Show when={!isQueryLog()}>
            <Footer />
        </Show>
    );
};

const App = () => {
    // A failed profile request has no other retry path, and the operator's
    // theme and profile edits depend on it.
    const retryFailedProfile = () => {
        if (dashboardState.profileFailed) {
            getProfileData();
        }
    };

    const handleStatusRetry = () => {
        retryFailedProfile();
        getDnsStatus();
    };

    onMount(() => {
        getDnsStatus();
        // The profile is an HTTP endpoint that works while the core is stopped,
        // so load it here; `retryFailedProfile` refetches it after a failure.
        // The menu reads it to hide the logout link on a userless install.
        getProfileData();

        const handleVisibilityChange = () => {
            if (document.visibilityState !== 'visible') {
                return;
            }
            retryFailedProfile();
            // A failed bootstrap or a stopped core left the store without a
            // usable status, so only the full check can restore the page.
            if (dashboardState.statusFailed || !dashboardState.isCoreRunning) {
                getDnsStatus();
            } else {
                getTimerStatus();
            }
        };

        document.addEventListener('visibilitychange', handleVisibilityChange);

        onCleanup(() => {
            document.removeEventListener('visibilitychange', handleVisibilityChange);
            stopStatusChecks();
        });
    });

    // React to language changes
    createEffect(() => {
        const language = dashboardState.language;
        const processing = dashboardState.processing;
        if (!processing && language) {
            intl.changeLanguage(language as LocalesType).then(() => {
                setHtmlLangAttr(language);
                LocalStorageHelper.setItem(LOCAL_STORAGE_KEYS.LANGUAGE, language);
            });
        }
    });

    // React to theme changes.  The profile theme is authoritative for the
    // signed-in operator; a userless install (auth disabled or GL-iNet) has no
    // operator theme in the profile and keeps it in `localStorage` only.
    createEffect(() => {
        const theme = dashboardState.name ? dashboardState.theme : getTheme();

        if (theme) setUITheme(theme);

        // The OS-scheme listener is registered for every preference: a guest's
        // choice lives in `localStorage` (written by `Footer`) rather than in
        // `dashboardState`, so it does not re-run this effect.  Re-checking the
        // preference here keeps an explicit choice intact while still applying
        // OS changes as soon as "auto" is selected.
        const colorSchemeMedia = window.matchMedia('(prefers-color-scheme: dark)');

        const handleChange = () => {
            const current = dashboardState.name ? dashboardState.theme : getTheme();

            // Re-resolve through `setUITheme` so the stored preference stays
            // "auto" instead of being overwritten with the resolved theme.
            if (current === THEMES.auto) setUITheme(THEMES.auto);
        };

        colorSchemeMedia.addEventListener('change', handleChange);
        onCleanup(() => {
            colorSchemeMedia.removeEventListener('change', handleChange);
        });
    });

    return (
        <HashRouter
            root={(props) => (
                <>
                    <Header />

                    <div class={s.banners}>
                        <Banners />
                    </div>

                    <div class={s.wrapper}>
                        <Sidebar />

                        <div class={s.bodyWrapper}>
                            <Show
                                when={dashboardState.statusFailed || !dashboardState.isCoreRunning}
                            >
                                <Show
                                    when={dashboardState.statusFailed}
                                    fallback={
                                        <StatusError
                                            message={intl.getMessage('dns_start_error_title')}
                                            processing={dashboardState.processing}
                                            reasons={[
                                                intl.getMessage('dns_start_error_port', {
                                                    port: dashboardState.dnsPort,
                                                }),
                                                intl.getMessage('dns_start_error_permission'),
                                                intl.getMessage('dns_start_error_address'),
                                            ]}
                                            action={intl.getMessage('dns_start_error_action')}
                                        />
                                    }
                                >
                                    <StatusError
                                        message={intl.getMessage('dns_status_error_short')}
                                        processing={dashboardState.processing}
                                        onRetry={handleStatusRetry}
                                    />
                                </Show>
                            </Show>

                            <Show
                                when={
                                    !dashboardState.processing &&
                                    !dashboardState.statusFailed &&
                                    dashboardState.isCoreRunning
                                }
                            >
                                {props.children}
                            </Show>

                            <RootFooter />
                        </div>
                    </div>

                    <Toasts />

                    <Icons />
                </>
            )}
        >
            <Route path={Paths.Dashboard} component={Dashboard} />
            <Route path={Paths.TopClients} component={TopClientsPage} />
            <Route path={Paths.TopQueriedDomains} component={TopQueriedDomainsPage} />
            <Route path={Paths.TopBlockedDomains} component={TopBlockedDomainsPage} />
            <Route path={Paths.TopUpstreams} component={TopUpstreamsPage} />
            <Route path={Paths.UpstreamAvgTime} component={UpstreamAvgTimePage} />
            <Route path={Paths.SettingsPage} component={Settings} />
            <Route path={Paths.Encryption} component={Encryption} />
            <Route path={Paths.Dns} component={DnsSettings} />
            <Route path={Paths.DnsPrivateReverse} component={PrivateReverse} />
            <Route path={Paths.DnsBlocklists} component={Blocklists} />
            <Route path={Paths.DnsAllowlists} component={Allowlists} />
            <Route path={Paths.CustomRules} component={UserRules} />
            <Route path={Paths.DnsRewrites} component={DNSRewrites} />
            <Route path={Paths.Dhcp} component={Dhcp} />
            <Route path={Paths.DhcpLeases} component={LeasesPage} />
            <Route path={Paths.Guide} component={SetupGuideRoute} />
            <Route path={Paths.Logs} component={QueryLog} />
            <Route path={Paths.InactivitySchedule} component={InactivityScheduleRoute} />
            <Route path={Paths.BlockedServices} component={BlockedServicesRoute} />
            <Route path={Paths.ClientsSchedule} component={ClientScheduleRoute} />
            <Route path={Paths.ClientsBlockedServices} component={ClientBlockedServicesRoute} />
            <Route path={Paths.ClientsProtection} component={ProtectionRoute} />
            <Route path={Paths.ClientsAdd} component={AddClientRoute} />
            <Route path={Paths.ClientsEditSchedule} component={ClientScheduleRoute} />
            <Route path={Paths.ClientsEditBlockedServices} component={ClientBlockedServicesRoute} />
            <Route path={Paths.ClientsEditProtection} component={ProtectionRoute} />
            <Route path={Paths.ClientsEdit} component={AddClientRoute} />
            <Route path={Paths.Clients} component={Clients} />
            <Route path="/" component={() => <Navigate href="/dashboard" />} />
        </HashRouter>
    );
};

export default App;
