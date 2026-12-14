/** Remember the destination that opened the picker, even if the selected
 * artwork changes while the system file dialog is open. */
export function createImagePicker<T extends string>(
  onSelect: (file: File, target: T) => void,
) {
  let input: HTMLInputElement | undefined
  let target: T | undefined
  function openFilePicker(kind: T) {
    target = kind
    input?.click()
  }

  const fileInput = () => (
    <input
      ref={(node) => (input = node)}
      type="file"
      accept="image/jpeg,image/png,image/webp"
      class="hidden"
      onChange={(event) => {
        const file = event.currentTarget.files?.[0]
        // Selecting the same file after cancelling the crop must fire again.
        event.currentTarget.value = ""
        if (file && target !== undefined) onSelect(file, target)
      }}
    />
  )

  return { fileInput, openFilePicker }
}
