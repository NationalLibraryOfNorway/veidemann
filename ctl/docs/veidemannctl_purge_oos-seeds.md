## veidemannctl purge oos-seeds

Preview or remove discovered seeds, allowing rediscovery

```
veidemannctl purge oos-seeds [flags]
```

### Options

```
      --all[=true|false]       Match all discoveries
      --domain-suffix string   Match this domain and its subdomains
      --dry-run[=true|false]   Preview matching URLs. Set to false to delete (default true)
  -h, --help[=true|false]      help for oos-seeds
```

### Options inherited from parent commands

```
      --config string                 Path to the config file to use (By default configuration file is stored under $HOME/.veidemann/contexts/
      --context string                The name of the context to use
      --insecure[=true|false]         If set, it will use an insecure connection
      --log-caller[=true|false]       include information about caller in log output
      --log-format string             set log format, available formats are: "pretty" or "json" (default "pretty")
      --log-level string              set log level, available levels are "panic", "fatal", "error", "warn", "info", "debug" and "trace" (default "info")
      --server string                 The address of the Veidemann server to use
      --server-name-override string   If set, it will override the virtual host name of authority (e.g. :authority header field) in requests
```

### SEE ALSO

* [veidemannctl purge](veidemannctl_purge.md)	 - Remove discoveries from Veidemann

