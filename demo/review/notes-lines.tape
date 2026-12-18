# What mint points out under the notes, a screenshot at each state: in the
# DEMO_AI_BREAKING world, a minor whose notes list a breaking change, the
# exclusion check answered exclude, the review's breaking line, aborted with n
# and the close with its next move to release it as a major, then released with
# -y, the breaking line a warning on the notes; in the world built afresh with
# DEMO_AI_MAINTENANCE, the maintenance line's review naming the spec files the
# exclusions left out, then released with -y, that line a warning too.
#
#   demo/review.sh notes-lines

Output "demo/out/review/notes-lines/notes-lines.gif"
Source "demo/look.tape"
# 60 rows: Wait+Screen reads the screen's first rows, so the run fits.
Set Height 2284

Hide
Type 'demo/world.sh release && source "${DEMO_WORLD:-/tmp/mint-demo}/profile.sh" && export DEMO_AI_BREAKING=1' Enter
Wait
Show

Type "mint release -m"
Enter
Wait+Screen /Release v1\.3\.2/
Sleep 1s
Type "y"
Wait+Screen /Exclude docs\/specs\/\*\* from the notes/
Sleep 500ms
Screenshot "demo/out/review/notes-lines/01-exclude-specs.png"
Sleep 1s
Type "e"
Wait+Screen /calls for a major: v2\.0\.0/
Wait+Screen /Release with these notes/
Sleep 500ms
Screenshot "demo/out/review/notes-lines/02-review-breaking.png"
Sleep 1s
Type "n"
Wait
Wait+Screen /Release it as a major/
Sleep 500ms
Screenshot "demo/out/review/notes-lines/03-aborted-major.png"
Sleep 1s

# The world built afresh, from inside the last one's repo, where profile.sh left
# the shell, so world.sh is named by the demo folder it exports: the breaking
# world again, released unattended.
Hide
Type `"$DEMO/world.sh" release && source "${DEMO_WORLD:-/tmp/mint-demo}/profile.sh" && export DEMO_AI_BREAKING=1`
Enter
Wait
Show

Type "mint release -m -y"
Enter
Wait
Wait+Screen /v1\.4\.0 +released/
Sleep 500ms
Screenshot "demo/out/review/notes-lines/04-yes-breaking.png"
Sleep 1s

# The maintenance world: the switch is set for world.sh too, which leaves
# docs/specs/** out of pigeon's notes.
Hide
Type `DEMO_AI_MAINTENANCE=1 "$DEMO/world.sh" release && source "${DEMO_WORLD:-/tmp/mint-demo}/profile.sh" && export DEMO_AI_MAINTENANCE=1`
Enter
Wait
Show

Type "mint release -m"
Enter
Wait+Screen /Release v1\.3\.2/
Sleep 1s
Type "y"
Wait+Screen /left out of the diff these notes read/
Wait+Screen /Release with these notes/
Sleep 500ms
Screenshot "demo/out/review/notes-lines/05-review-left-out.png"
Sleep 1s
Type "n"
Wait
Sleep 500ms

# The maintenance world again, released unattended.
Hide
Type `DEMO_AI_MAINTENANCE=1 "$DEMO/world.sh" release && source "${DEMO_WORLD:-/tmp/mint-demo}/profile.sh" && export DEMO_AI_MAINTENANCE=1`
Enter
Wait
Show

Type "mint release -m -y"
Enter
Wait
Wait+Screen /v1\.4\.0 +released/
Sleep 500ms
Screenshot "demo/out/review/notes-lines/06-yes-left-out.png"
Sleep 1s
