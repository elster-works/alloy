import { useNavigate } from "@solidjs/router"

import { PasskeyField, PasskeyForm } from "@/components/auth/passkey-form"
import { message, t } from "@/i18n"
import { signUpWithPasskey } from "@/lib/auth-client"
import { toastAuthAttemptFailure } from "@/lib/auth-flow"
import { createForm } from "@/lib/form"
import { validateUsername } from "@/lib/form-validators"
import { reloadPublicConfig } from "@/lib/public-config"
import { ArrowRightIcon } from "@/ui/icons"

interface PasskeySignUpFormProps {
  /**
   * Whether the new account goes on to the welcome dialog. The first admin,
   * made during setup, does not.
   */
  welcome?: boolean
  /** The token of the invite this sign-up goes through. */
  invite?: string
}

export function PasskeySignUpForm(props: PasskeySignUpFormProps) {
  const navigate = useNavigate()

  const form = createForm({
    defaultValues: { username: "" },
    validators: { username: { onChange: validateUsername } },
    onSubmit: async (values) => {
      try {
        await signUpWithPasskey({
          username: values.username.trim(),
          invite: props.invite,
        })
      } catch (cause) {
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
        // The sign-up page sends a signed-in visitor home and the setup page
        // does once setup is done; this navigation comes after theirs and
        // wins. The next step shows the account's recovery key, then goes on
        // from there.
        navigate(
          props.welcome === false
            ? "/recovery-key"
            : "/recovery-key?welcome=true",
          { replace: true },
        )
      } catch (cause) {
        toastAuthAttemptFailure(
          "passkey sign-up",
          message("Couldn't finish passkey account setup"),
          cause,
        )
      }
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
