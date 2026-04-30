package version

var (
    BuildDate   = "dev"
    CommitCount = "0"
    GitMessage  = "本地开发"
)

func String() string { return BuildDate + "-" + CommitCount }