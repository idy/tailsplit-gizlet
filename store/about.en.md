## Your exit node, for the sites that need it

TailSplit routes the handheld's traffic through an exit node of your own Tailscale network, your *tailnet*, and decides site by site what goes through it. The browser, the Store, apps' AI and games all follow the same rules, with nothing to set up in each of them.

- **Split or global.** In Split mode, sites on the built-in GFWList, Gizlet's own sites such as gizlet.io, and your own proxy rules use the exit node and everything else stays direct. Global mode sends all Internet traffic through it and keeps the local network direct, so SSH and printers keep working.
- **Your own rules.** Add a domain or an IP range on the on-screen keyboard, as proxied or direct, and remove it again from the same page. GFWList ships with the service and updates when you ask.
- **Sign in with your phone.** Press **Sign in**, scan the code and sign in to your Tailscale account in the phone's browser. A second code opens this handheld in the Tailscale admin console to turn off sign-in expiry, so it stays signed in until you sign out.
- **Choose the exit node on the handheld.** Pick any online exit node of your tailnet, test its latency, and see the traffic going through it.
- **Runs in the background.** It reconnects at boot and after sleep, and keeps routing while you play.

## Getting started

1. Make sure your tailnet has an exit node: a device running `tailscale up --advertise-exit-node`, approved in the admin console.
2. Install TailSplit from the Store's **Services**, open **Services → TailSplit → Open settings** and press **Sign in**.
3. Scan the code with your phone and sign in, then scan the second code and choose **Disable Key Expiry** for the handheld.
4. Choose an exit node. The proxy turns on; switch it off on the same page.

Connecting needs a Gizlet OS whose kernel has TUN devices; on an older system card the settings say so, and signing in works already. TailSplit is open source (GPL-3.0-or-later), built on [TailSplit](https://github.com/idy/tailsplit) and sing-box. It is not made or supported by Tailscale Inc.
