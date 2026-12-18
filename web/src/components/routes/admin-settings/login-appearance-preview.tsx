import { createMemo, createSignal, Show } from "solid-js"

import type {
  AdminConfig,
  LoginSplashConfig,
  PublicAuthConfig,
} from "@/api/schema.gen"
import { AuthPageFrame } from "@/components/auth/auth-page-frame"
import { LoginForm } from "@/components/routes/login/login-page-inner"
import { SignUpForm } from "@/components/routes/sign-up/sign-up-page-inner"
import { t } from "@/i18n"
import { canOidcSignUp, canSignUp } from "@/lib/auth-access"
import { Slider } from "@/ui/components/slider"
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/ui/components/tooltip"
import { cn, sliderValue } from "@/ui/lib/utils"

type AuthPreviewMode = "login" | "sign-up"

/**
 * Build the public auth config the login/sign-up pages consume from the admin
 * runtime config, so the preview renders the exact same buttons users see.
 */
function toPublicAuthConfig(
  config: AdminConfig,
  loginSplash: LoginSplashConfig,
): PublicAuthConfig {
  return {
    setupRequired: false,
    openRegistrations: config.openRegistrations,
    passkeyEnabled: config.passkeyEnabled,
    requireAuthToBrowse: config.requireAuthToBrowse,
    oidc: config.oidc.enabled
      ? {
          displayName: config.oidc.displayName,
          allowSignUp: config.oidc.allowSignUp,
        }
      : null,
    loginSplash,
  }
}

function AuthPreviewContent(props: {
  mode: AuthPreviewMode
  config: PublicAuthConfig
}) {
  return (
    <AuthPageFrame splash={props.config.loginSplash} fill>
      <Show
        when={props.mode === "login"}
        fallback={<SignUpForm config={props.config} passkeySupported />}
      >
        <LoginForm config={props.config} passkeySupported />
      </Show>
    </AuthPageFrame>
  )
}

function BackdropTreatmentControls(props: {
  blurPx: number
  darkenOpacity: number
  disabled?: boolean
  onBlurPxChange: (value: number) => void
  onDarkenOpacityChange: (value: number) => void
}) {
  return (
    <div class="bg-surface border-border grid gap-6 rounded-xl border p-5 @xl/panel:grid-cols-2">
      <div class="flex min-w-0 flex-col gap-2">
        <div class="flex items-center justify-between gap-3 text-sm font-medium">
          <span>{t("Blur")}</span>
          <span class="text-foreground-dim text-xs tabular-nums">
            {props.blurPx}
            {t("px")}
          </span>
        </div>
        <Slider
          value={[props.blurPx]}
          min={0}
          max={48}
          step={1}
          disabled={props.disabled}
          aria-label={t("Blur")}
          onValueChange={(value) => props.onBlurPxChange(sliderValue(value))}
        />
      </div>
      <div class="flex min-w-0 flex-col gap-2">
        <div class="flex items-center justify-between gap-3 text-sm font-medium">
          <span>{t("Fade")}</span>
          <span class="text-foreground-dim text-xs tabular-nums">
            {Math.round(props.darkenOpacity * 100)}
            {"%"}
          </span>
        </div>
        <Slider
          value={[props.darkenOpacity]}
          min={0}
          max={1}
          step={0.01}
          disabled={props.disabled}
          aria-label={t("Fade")}
          onValueChange={(value) =>
            props.onDarkenOpacityChange(sliderValue(value))
          }
        />
      </div>
    </div>
  )
}

function modeButtonClass(active: boolean, disabled?: boolean): string {
  return cn(
    "rounded-[5px] px-3 py-1 text-xs font-medium transition-colors",
    active ? "bg-surface-raised text-foreground" : "text-foreground-muted",
    disabled ? "cursor-not-allowed opacity-50" : "hover:text-foreground",
  )
}

function ModeToggle(props: {
  mode: AuthPreviewMode
  onChange: (mode: AuthPreviewMode) => void
  signUpDisabled?: boolean
  signUpDisabledReason?: string
}) {
  return (
    <div class="border-border bg-surface/95 absolute top-3 right-3 z-20 inline-flex rounded-lg border p-0.5 shadow-sm backdrop-blur-md">
      <button
        type="button"
        aria-pressed={props.mode === "login" ? "true" : "false"}
        onClick={() => props.onChange("login")}
        class={modeButtonClass(props.mode === "login")}
      >
        {t("Login")}
      </button>
      <Show
        when={props.signUpDisabled}
        fallback={
          <button
            type="button"
            aria-pressed={props.mode === "sign-up" ? "true" : "false"}
            onClick={() => props.onChange("sign-up")}
            class={modeButtonClass(props.mode === "sign-up")}
          >
            {t("Sign up")}
          </button>
        }
      >
        <Tooltip>
          {/* aria-disabled rather than the disabled attribute so the control
                still emits hover events and can show the tooltip. */}
          <TooltipTrigger
            render={(triggerProps) => (
              <button
                {...triggerProps}
                type="button"
                aria-disabled="true"
                aria-pressed={props.mode === "sign-up" ? "true" : "false"}
                class={modeButtonClass(props.mode === "sign-up", true)}
              >
                {t("Sign up")}
              </button>
            )}
          />
          <TooltipContent side="bottom">
            {props.signUpDisabledReason ?? t("Sign-ups are disabled")}
          </TooltipContent>
        </Tooltip>
      </Show>
    </div>
  )
}

export function LoginAppearancePreview(props: {
  config: AdminConfig
  splash: LoginSplashConfig
  blurPx: number
  darkenOpacity: number
  controlsDisabled?: boolean
  onBlurPxChange: (value: number) => void
  onDarkenOpacityChange: (value: number) => void
}) {
  const [mode, setMode] = createSignal<AuthPreviewMode>("login")

  const authConfig = createMemo(() =>
    toPublicAuthConfig(props.config, props.splash),
  )

  // Mirror the real sign-up page guard: with no sign-up methods the form would
  // render empty, so disable the sign-up preview entirely.
  const previewMode = (): AuthPreviewMode =>
    canSignUp(authConfig()) ? mode() : "login"

  return (
    <div class="flex flex-col gap-4">
      <div
        role="group"
        aria-label={
          previewMode() === "login"
            ? t("Login page preview")
            : t("Sign-up page preview")
        }
        class="border-border bg-background @container/preview relative h-[480px] overflow-hidden rounded-lg border select-none"
      >
        {/* Keep the real auth forms inert while the preview switch stays usable. */}
        <div inert class="pointer-events-none h-full w-full">
          <AuthPreviewContent mode={previewMode()} config={authConfig()} />
        </div>
        <ModeToggle
          mode={previewMode()}
          onChange={setMode}
          signUpDisabled={!canSignUp(authConfig())}
          signUpDisabledReason={
            canOidcSignUp(authConfig())
              ? t("Single sign-on creates accounts from the sign-in page.")
              : t("Sign-ups are disabled")
          }
        />
      </div>

      <BackdropTreatmentControls
        blurPx={props.blurPx}
        darkenOpacity={props.darkenOpacity}
        disabled={props.controlsDisabled}
        onBlurPxChange={props.onBlurPxChange}
        onDarkenOpacityChange={props.onDarkenOpacityChange}
      />
    </div>
  )
}
