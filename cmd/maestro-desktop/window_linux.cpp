//go:build desktop

#include <QApplication>
#include <QCloseEvent>
#include <QMessageBox>
#include <QShortcut>
#include <QVersionNumber>
#include <QtWebEngineCore/qtwebenginecoreglobal.h>
#include <QtWebEngineCore/QWebEngineProfile>
#include <QtWebEngineCore/QWebEngineFullScreenRequest>
#include <QtWebEngineCore/QWebEnginePage>
#include <QtWebEngineCore/QWebEngineSettings>
#include <QtWebEngineWidgets/QWebEngineView>

extern "C" int sharedHost();
extern "C" void resetHost();

class MaestroWindow final : public QWebEngineView {
    Qt::WindowStates previousState = Qt::WindowNoState;

public:
    explicit MaestroWindow(QWebEngineProfile &profile) {
        setPage(new QWebEnginePage(&profile, this));
    }

    void setFullscreen(bool enable) {
        if (enable == isFullScreen()) return;
        if (enable) {
            previousState = windowState();
            showFullScreen();
        } else {
            setWindowState(previousState);
        }
    }

    bool canLeave() {
        return !sharedHost() || QMessageBox::warning(
            this, "Stop sharing Maestro?",
            "Stopping this server will disconnect all remote clients and close its sessions. Stop server?",
            QMessageBox::Yes | QMessageBox::No, QMessageBox::No) == QMessageBox::Yes;
    }

    void closeEvent(QCloseEvent *event) override {
        if (canLeave()) event->accept();
        else event->ignore();
    }
};

extern "C" int runWindow(char *url, void *icon, int size) {
    int argc = 1;
    char name[] = "maestro-desktop";
    char *argv[] = {name, nullptr};
    QApplication app(argc, argv);
    // The workspace requires container queries and dynamic viewport units.
    const auto chromium = QVersionNumber::fromString(QString::fromLatin1(qWebEngineChromiumVersion()));
    if (chromium.majorVersion() < 108) {
        QMessageBox::critical(nullptr, "Update Qt WebEngine",
            QString("Maestro requires Qt WebEngine with Chromium 108 or newer. "
                    "This installation uses Chromium %1.").arg(chromium.toString()));
        return 1;
    }

    // Destroy the page before flushing the persistent profile on shutdown.
    QWebEngineProfile profile(QStringLiteral("Maestro"));
    MaestroWindow window(profile);
    QPixmap pixmap;
    pixmap.loadFromData(static_cast<const uchar *>(icon), size);
    window.setWindowIcon(QIcon(pixmap));
    window.setWindowTitle("Maestro");
    window.resize(1200, 800);
    window.setMinimumSize(420, 480);
    window.settings()->setAttribute(QWebEngineSettings::FullScreenSupportEnabled, true);
    QObject::connect(window.page(), &QWebEnginePage::fullScreenRequested, &window,
        [&window](QWebEngineFullScreenRequest request) {
            request.accept();
            window.setFullscreen(request.toggleOn());
        });
    const QUrl launcher(QString::fromUtf8(url));
    QShortcut back(QKeySequence("Ctrl+Shift+L"), &window);
    QObject::connect(&back, &QShortcut::activated, &window, [&]() {
        if (!window.canLeave()) return;
        resetHost();
        window.load(launcher);
    });
    window.load(launcher);
    window.show();
    return app.exec();
}
