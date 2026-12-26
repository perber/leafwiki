import { createBrowserRouter, Navigate, RouteObject } from 'react-router'
import {
  AcceptInvitePage,
  ForgotPasswordForm,
  LoginForm,
  PageEditor,
  PageHistoryPage,
  PageViewer,
  PermalinkRedirect,
  ResetPasswordPage,
  RootRedirect,
  SharedLinkUnavailablePage,
  SharedViewPage,
} from './lazy-routes'
import { settingsSections } from '@/lib/registries/settingsSectionRegistry'
import ExternalRedirect from '../auth/ExternalRedirect'
import SettingsIndexRedirect from '../settings/SettingsIndexRedirect'
import SettingsLayout from '../settings/SettingsLayout'
import SettingsSectionGuard from '../settings/SettingsSectionGuard'
import AuthWrapper from './RouterAuthWrapper'
import ReadOnlyWrapper from './RouterReadOnlyWrapper'

export const createLeafWikiRouter = (
  isReadOnlyViewer: boolean,
  authDisabled: boolean,
  enableRevision: boolean,
  loginUrl: string,
  smtpEnabled: boolean,
  basename?: string,
) =>
  createBrowserRouter(
    [
      {
        path: '/login',
        element: authDisabled ? (
          <Navigate to="/" replace />
        ) : loginUrl ? (
          <ExternalRedirect to={loginUrl} />
        ) : (
          <LoginForm />
        ),
      },
      // Local-account password-reset/invite pages only make sense with real
      // accounts and SMTP configured — gated the same way as /login (auth
      // disabled or an external login URL both mean "no built-in login form",
      // so these can't be reached meaningfully either), plus smtpEnabled
      // specifically since the backend use cases return ErrEmailDisabled
      // otherwise.
      {
        path: '/forgot-password',
        element:
          authDisabled || loginUrl || !smtpEnabled ? (
            <Navigate to="/login" replace />
          ) : (
            <ForgotPasswordForm />
          ),
      },
      {
        path: '/reset-password',
        element:
          authDisabled || loginUrl || !smtpEnabled ? (
            <Navigate to="/login" replace />
          ) : (
            <ResetPasswordPage />
          ),
      },
      {
        path: '/accept-invite',
        element:
          authDisabled || loginUrl || !smtpEnabled ? (
            <Navigate to="/login" replace />
          ) : (
            <AcceptInvitePage />
          ),
      },
      {
        path: '/',
        element: isReadOnlyViewer ? (
          <ReadOnlyWrapper>
            <RootRedirect />
          </ReadOnlyWrapper>
        ) : (
          <AuthWrapper>
            <RootRedirect />
          </AuthWrapper>
        ),
      },
      {
        // Compat redirect — user management now lives at /settings/users;
        // SettingsSectionGuard there preserves the external userManagementUrl
        // special case and the admin-role gate.
        path: '/users',
        element: <Navigate to="/settings/users" replace />,
      },
      {
        path: '/settings',
        element: isReadOnlyViewer ? (
          <Navigate to="/" replace />
        ) : (
          <AuthWrapper>
            <SettingsLayout />
          </AuthWrapper>
        ),
        children: [
          { index: true, element: <SettingsIndexRedirect /> },
          ...settingsSections.map((section) => ({
            path: section.path,
            element: (
              <SettingsSectionGuard section={section}>
                <section.Component />
              </SettingsSectionGuard>
            ),
          })),
          ...settingsSections.flatMap((section) =>
            (section.redirectFrom ?? []).map((oldPath) => ({
              path: oldPath,
              element: <Navigate to={`/settings/${section.path}`} replace />,
            })),
          ),
        ],
      },
      {
        path: '/e/*',
        element: isReadOnlyViewer ? (
          <Navigate to="/" />
        ) : (
          <AuthWrapper>
            <PageEditor />
          </AuthWrapper>
        ),
      },
      {
        path: '/history/*',
        element: !enableRevision ? (
          <Navigate to="/" replace />
        ) : isReadOnlyViewer ? (
          <ReadOnlyWrapper>
            <PageHistoryPage />
          </ReadOnlyWrapper>
        ) : (
          <AuthWrapper>
            <PageHistoryPage />
          </AuthWrapper>
        ),
      },
      {
        path: '/p/:id/:slug?',
        element: isReadOnlyViewer ? (
          <ReadOnlyWrapper>
            <PermalinkRedirect />
          </ReadOnlyWrapper>
        ) : (
          <AuthWrapper>
            <PermalinkRedirect />
          </AuthWrapper>
        ),
      },
      {
        // Share links (#1252): the token is the only authorization, so the
        // viewer stays outside the auth wrappers for every configuration and
        // never redirects to a login page.
        path: '/s/:token/:pageId?',
        element: <SharedViewPage />,
      },
      {
        // Every other path under /s (/s, /s/, extra segments) is no share
        // link either, and must not fall through to a wiki page and its
        // login redirect.
        path: '/s/*',
        element: <SharedLinkUnavailablePage />,
      },
      {
        path: '*',
        element: isReadOnlyViewer ? (
          <ReadOnlyWrapper>
            <PageViewer />
          </ReadOnlyWrapper>
        ) : (
          <AuthWrapper>
            <PageViewer />
          </AuthWrapper>
        ),
      },
    ] satisfies RouteObject[],
    { basename: basename || undefined },
  )
