English | [日本語](./README.md)

# yt-dlp:G

Available on both Windows and Linux.

## Installation

1. Open **Releases** on the right side of this page.

2. Download the zip file for the version you want to use, and extract (unzip) it.

## How to Launch

### For Windows

1. Open the extracted folder.

2. Double-click the 'yt-dlp-g.exe' file to launch the application.

(Windows Defender protection may appear. If so, please check the **Help** section for instructions.)

### For Linux

1. Open your terminal and navigate to the extracted folder.

(If you do not know how to navigate to the folder, please check the **Help** section.)

2. Run the following commands in order to launch the application:

    chmod +x yt-dlp-g

    ./yt-dlp-g

(If an error occurs on launch, please check the **Help** section.)

### Initial Setup

If required tools (yt-dlp / ffmpeg) are missing on first launch, a Setup screen will appear.
Click **Install** to automatically download and configure them. Once completed, the main screen will open.

## Help

"If you don't know how to navigate to the folder on Linux"

1. Rename the extracted folder to 'yt-dlp-g' and move it to your 'home' (home directory).

2. Enter the following command in the terminal to navigate to the folder:

    cd ~/yt-dlp-g

"If it fails to launch on Linux (Required Packages)"

Depending on your environment, the following packages may be required:

  Arch Linux:

    sudo pacman -S --needed webkit2gtk-4.1 gtk3 tar

  Ubuntu / Debian:

    sudo apt install libwebkit2gtk-4.1-0 libgtk-3-0 tar

"If Windows protection appears"

1. Click "More info".

2. Click "Run anyway".

##### You can check for the latest versions on the Releases page of this repository.
