# Contributing to the ORC plugin for text

This repository follows the [ORC contributing guide](https://github.com/layerai/orc/blob/main/CONTRIBUTING.md):
the same Code of Conduct, pull request process and [DCO](https://developercertificate.org/) sign-off
(`git commit -s`). What is specific here:

- The plugin works on files itself and makes no network requests, so it asks for no hosts. Keep it
  that way: a change that needs a service belongs in another plugin.
- A change to how text is drawn changes what the plugin builds, so it comes with a version bump: orc
  identifies a release by its checksum, and every asset it built goes stale.
- Bundle only fonts under the SIL Open Font License or a license as free, and credit them in
  `NOTICE`. Keep the bundled set small: projects bring their own fonts.

## License

By contributing, you agree that your contributions are licensed under the [Apache License 2.0](LICENSE).
