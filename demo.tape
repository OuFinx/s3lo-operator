# Records docs/assets/demo.gif against the containerd node that scripts/e2e.sh starts:
#
#   brew install vhs
#   DEMO=1 scripts/e2e.sh
Output docs/assets/demo.gif

Set Shell bash
Set FontSize 15
Set Width 1300
Set Height 440
Set Padding 24
Set Theme "Catppuccin Mocha"
Set TypingSpeed 35ms

Hide
Type "docker exec -it -e PS1='node$ ' $NODE sh" Enter
Sleep 1s
Type "ctr() { /usr/local/bin/ctr $@; }; pull() { ctr images pull --hosts-dir /etc/containerd/certs.d $1; }; run() { ctr run --rm --snapshotter native -t $@; }; clear" Enter
Sleep 500ms
Show

Type "# containerd learns where s3.local lives from one file the proxy writes" Enter
Type "cat /etc/containerd/certs.d/s3.local/hosts.toml" Enter
Sleep 2500ms
Type "clear" Enter
Type "# the image comes out of the bucket, no registry in between" Enter
Type "pull s3.local/images/busybox:1" Enter
Sleep 3500ms
Type "run s3.local/images/busybox:1 demo echo 'hello from S3'" Enter
Sleep 4s
