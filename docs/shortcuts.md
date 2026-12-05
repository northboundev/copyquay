# Copyquay shortcuts for iPhone and iPad

[Leer en español](shortcuts.es.md)

Open the Tailscale app and make sure it says **Connected**. You should be able to open your Copyquay hub in Safari. Replace `https://copyquay.tail1234.ts.net` in every step with the HTTPS address of your own hub.

In Shortcuts, tap **+** to create a shortcut. Search for actions by name and tap one to add it. To use the result of an earlier action, tap the input field, choose **Select Variable**, and tap the result under that action.

## Send to Copyquay

Use this shortcut from the share sheet to send one selection of text, one link or one image.

1. Name the shortcut **Send to Copyquay**. Open its **Details** (the ⓘ button) and turn on **Show in Share Sheet**. In the **Receive** action at the top, select **Text**, **URLs** and **Images**. For **If there's no input**, select **Get Clipboard** so the shortcut can also run from Siri or a button.
2. Add **Get Type** with **Shortcut Input** as its input. Add **If**, set its input to the result of **Get Type**, and set the condition to **is Image**.
3. In the **If** branch, add **Convert Image**. Set its input to **Shortcut Input** and choose **PNG**. You can choose JPEG if your images are too large for the hub.
4. Below it, add **Get Contents of URL** with `https://copyquay.tail1234.ts.net/share`. Expand the action, select **POST** as the method and **Form** as the request body. Add a field of type **File** with the key `file` and choose the result of **Convert Image** as its value.
5. Under **Otherwise**, add **Text** and insert the **Shortcut Input** variable into it. Add another **Get Contents of URL** with the same address, method **POST**, and request body **Form**. Add a field of type **Text** with the key `text` and choose the result of the **Text** action as its value.
6. Tap **Done**. Share a link from Safari or one image from Photos and choose **Send to Copyquay**. If Shortcuts asks for permission to connect, allow access to your hub. Open Copyquay to check that the item appears in History.

See [Apple’s guide to the share sheet](https://support.apple.com/en-us/guide/shortcuts/apd163eb9f95/ios) and [configuring a web request](https://support.apple.com/en-us/guide/shortcuts/apd58d46713f/ios).

## Copy latest from Copyquay

1. Create a shortcut named **Copy latest from Copyquay**. Add **Get Headers of URL** and enter `https://copyquay.tail1234.ts.net/api/clips/latest`.
2. Add **Get Dictionary Value**. Use the result of **Get Headers of URL** as the dictionary and `X-Copyquay-Clip-Id` as the key. Add **Set Variable** for this value and name it `Clip ID`. If your device returns lowercase header names, use `x-copyquay-clip-id` as the key.
3. Add **If**, select `Clip ID`, and choose **does not have any value**. Under **If**, add **Show Alert** with “Copyquay has no clips yet”, followed by **Stop This Shortcut**. Add the remaining actions below **End If**.
4. Add another **Get Dictionary Value** from the original **Get Headers of URL** result, with key `ETag` (or `etag` if lowercase). Add **Get Contents of URL** for the same `/api/clips/latest` address, with method **GET**. Under **Headers**, add `If-Match` and select the ETag dictionary value, including its quotes. This keeps the download and confirmation matched even if another device sends a clip in between.
5. Add **If** with the **Get Contents of URL** result and **does not have any value** as the condition. Under **If**, add **Show Alert** with “The latest clip changed. Run the shortcut again”, followed by **Stop This Shortcut**.
6. Below **End If**, add **Copy to Clipboard** and select the result of **Get Contents of URL** from step 4. Leave the result in its original format so images can be pasted as images.
7. Add one more **Get Contents of URL**. Enter `https://copyquay.tail1234.ts.net/api/clips/`, insert the `Clip ID` variable immediately after the slash, and type `/ack` after the variable. Set method **POST** and select **Form** with zero fields for an empty request body. This confirms delivery so Copyquay can show that the device copied the clip.
8. Send a test clip from a different device, run the shortcut and paste into Notes. In Copyquay, check the clip’s delivery status.

## Run the shortcuts faster

- **Action button.** On an iPhone with the Action button, open **Settings › Action Button**, swipe to **Shortcut**, tap **Choose a Shortcut**, and select one. Press and hold the Action button to run it. [Apple’s Action button guide](https://support.apple.com/en-us/guide/shortcuts/apdfea15680b/ios)
- **Back Tap.** On supported iPhones, open **Settings › Accessibility › Touch › Back Tap**. Choose **Double Tap** or **Triple Tap**, then select a shortcut. [Apple’s Back Tap guide](https://support.apple.com/en-us/guide/shortcuts/apd897693606/ios)
- **Siri.** Say “Siri, Copy latest from Copyquay” or “Siri, Send to Copyquay”. Use the name shown in your Shortcuts app.
- **iPad.** Both shortcuts work from the Shortcuts app and Siri, and **Send to Copyquay** also appears in the share sheet. You can add a Shortcuts widget to the Home Screen for one-tap access.
