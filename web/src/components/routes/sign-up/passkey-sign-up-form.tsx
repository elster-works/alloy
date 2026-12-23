import { useNavigate } from "@solidjs/router"
import { onSettled } from "solid-js"

import { PasskeyField, PasskeyForm } from "@/components/auth/passkey-form"
import { message, t } from "@/i18n"
import { signUpWithPasskey } from "@/lib/auth-client"
import { toastAuthAttemptFailure } from "@/lib/auth-flow"
import { holdSignedInRedirect } from "@/lib/auth-guards"
import { createForm } from "@/lib/form"
import { validateUsername } from "@/lib/form-validators"
import { reloadPublicConfig } from "@/lib/public-config"
import { searchHref } from "@/lib/route-search"
import { ArrowRightIcon } from "@/ui/icons"

interface PasskeySignUpFormProps {
  /**
   * Whether the new account goes on to the welcome dialog. The first admin,
   * made during setup, does not.
   */
  welcome?: boolean
  /** The token of the invite this sign-up goes through. */
  invite?: string
  /** The device sign-in to return to once the recovery key is saved. */
  handoff?: string
}

export function PasskeySignUpForm(props: PasskeySignUpFormProps) {
  const navigate = useNavigate()
  onSettled(() => () => holdSignedInRedirect(false))

  const form = createForm({
    defaultValues: { username: "" },
    validators: { username: { onChange: validateUsername } },
    onSubmit: async (values) => {
      const next = searchHref("/recovery-key", {
        welcome: props.welcome === false ? null : "true",
        redirect: props.handoff,
      })
      // The new account is signed in before this page moves on. With a
      // handoff, the redirect would open the consent page and skip the key.
      holdSignedInRedirect(true)
      try {
        await signUpWithPasskey({
          username: values.username.trim(),
          invite: props.invite,
        })
      } catch (cause) {
        holdSignedInRedirect(false)
        toastAuthAttemptFailure(
          "passkey sign-up",
          message("Couldn't create your passkey account"),
          cause,
        )
        return
      }
      try {
        // The first account ends setup, and the root guard sends every page
        // to /setup until the config says so.
        await reloadPublicConfig()
      } catch (cause) {
        toastAuthAttemptFailure(
          "passkey sign-up",
          message("Couldn't finish passkey account setup"),
          cause,
        )
      }
      // The setup page sends a signed-in visitor home once setup is done;
      // this navigation comes after that one and wins. The next step shows
      // the account's recovery key, then goes on from there.
      navigate(next, { replace: true })
      holdSignedInRedirect(false)
    },
  })

  return (
    <PasskeyForm
      form={form}
      submit={
        <>
          {t("Create account with passkey")}
          <ArrowRightIcon />
        </>
      }
    >
      <PasskeyField form={form} name="username" placeholder="funkbild" />
    </PasskeyForm>
  )
}
