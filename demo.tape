Output demo.gif

Set Shell "zsh"
Set FontSize 14
Set Width 1280
Set Height 740
Set Padding 16
Set Framerate 30
Set Theme "Catppuccin Mocha"

Hide
Type "./sangiyo"
Enter
Sleep 1.2s
Show

Sleep 1.5s

# Browse jobs and read side-pane descriptions
Type "j"
Sleep 1.0s
Type "j"
Sleep 1.2s
Type "j"
Sleep 1.0s

# Scroll the right-hand description pane
Type "J"
Sleep 0.9s
Type "K"
Sleep 0.6s

# Filter jobs to Explicit 병특, then Junior
Type "]"
Sleep 1.0s
Type "]"
Sleep 1.0s

# Switch to Companies tab
Tab
Sleep 1.2s
Type "j"
Sleep 0.8s
Type "j"
Sleep 0.8s

# Open Companies filter/options menu and filter to Unmatched
Type "f"
Sleep 1.0s
Type "j"
Sleep 0.4s
Type "j"
Sleep 0.5s
Enter
Sleep 1.2s

# Search companies by region
Type "/"
Sleep 0.4s
Type "강남"
Sleep 0.5s
Enter
Sleep 1.2s

# Show keybindings help modal
Type "?"
Sleep 1.4s
Escape
Sleep 0.4s
Type "q"
Sleep 0.3s
