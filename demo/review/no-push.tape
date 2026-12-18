# A release whose branch takes no pushes ([release] push_branch = false), its
# exclusion check's question answered exclude: the check's ↓ line saying the
# answers are not written yet, the question about them once the release is out,
# answered n, the answers node left to you and the [release] key under next;
# then, in the world built afresh, the same release answered y, the answers
# written to .mint.toml, uncommitted. The world's .mint.toml lists scripts/ and
# old/, which matches no file, so the key under next runs over several lines.
#
#   demo/review.sh no-push

Output "demo/out/review/no-push/no-push.gif"
Source "demo/look.tape"
# 60 rows: Wait+Screen reads the screen's first rows, so the run fits.
Set Height 2284

Hide
Type `demo/world.sh release && source "${DEMO_WORLD:-/tmp/mint-demo}/profile.sh" && printf '%s\n' 'ai_command = "claude -p"' 'max_prompt_bytes = 20800' '' '[release]' 'push_branch = false' 'changelog = false' 'diff_exclude = ["scripts/", "old/"]' '' '[release.hooks]' 'post_release = "./scripts/notify.sh"' >.mint.toml && git commit -qam "chore: the release branch takes no pushes" && git push -q origin main && clear`
Enter
Wait
Show

Type "mint release -m"
Enter
Wait+Screen /Release v1\.3\.2/
Sleep 1s
Type "y"
Wait+Screen /Exclude docs\/specs\/\*\* from the notes/
Sleep 1s
Type "e"
Wait+Screen /asked at the end/
Sleep 500ms
Screenshot "demo/out/review/no-push/01-check-not-written.png"
Wait+Screen /Release with these notes/
Sleep 1s
Type "y"
Wait+Screen /Write this run's answers/
Sleep 500ms
Screenshot "demo/out/review/no-push/02-question.png"
Sleep 1s
Type "n"
Wait
Wait+Screen /left to you/
Sleep 500ms
Screenshot "demo/out/review/no-push/03-left-to-you.png"
Sleep 1s

# The world built afresh, from inside the last one's repo, where profile.sh left
# the shell, so world.sh is named by the demo folder it exports.
Hide
Type `"$DEMO/world.sh" release && source "${DEMO_WORLD:-/tmp/mint-demo}/profile.sh" && printf '%s\n' 'ai_command = "claude -p"' 'max_prompt_bytes = 20800' '' '[release]' 'push_branch = false' 'changelog = false' 'diff_exclude = ["scripts/", "old/"]' '' '[release.hooks]' 'post_release = "./scripts/notify.sh"' >.mint.toml && git commit -qam "chore: the release branch takes no pushes" && git push -q origin main && clear`
Enter
Wait
Show

Type "mint release -m"
Enter
Wait+Screen /Release v1\.3\.2/
Sleep 1s
Type "y"
Wait+Screen /Exclude docs\/specs\/\*\* from the notes/
Sleep 1s
Type "e"
Wait+Screen /Release with these notes/
Sleep 1s
Type "y"
Wait+Screen /Write this run's answers/
Sleep 1s
Type "y"
Wait
Wait+Screen /written to \.mint\.toml, uncommitted/
Sleep 500ms
Screenshot "demo/out/review/no-push/04-written.png"
Sleep 1s
