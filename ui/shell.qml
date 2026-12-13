//@ pragma AppId dev.alkali.shell
//@ pragma Env QT_WAYLAND_DISABLE_WINDOWDECORATION=1
//@ pragma Env QSG_RENDER_LOOP=threaded
//@ pragma UseQApplication

pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Layouts
import Quickshell
import Quickshell.Wayland
import qs.Common as App
import qs.Services as AppServices
import qs.DCommon.Common
import qs.DCommon.Common as DC
import qs.DCommon.Widgets

ShellRoot {
    id: root

    readonly property string apiURL: {
        const value = Quickshell.env("ALKALI_API_URL");
        return value && value.length > 0 ? value : "http://127.0.0.1:18081";
    }
    readonly property string apiToken: Quickshell.env("ALKALI_API_TOKEN") || ""

    property int selected: -1
    property int searchSeq: 0
    property var preview: null
    property string previewPath: ""
    property string searchStatus: ""
    property string indexLabel: ""
    property string errorText: ""

    readonly property string previewImage: {
        if (!preview || !preview.file || preview.file.kind !== "image")
            return "";
        return encodeURI("file://" + preview.file.path);
    }

    function request(method, path, body, callback) {
        const xhr = new XMLHttpRequest();
        xhr.open(method, apiURL + path);
        xhr.timeout = 30000;
        if (apiToken.length > 0)
            xhr.setRequestHeader("Authorization", "Bearer " + apiToken);
        if (body !== null)
            xhr.setRequestHeader("Content-Type", "application/json");
        xhr.onreadystatechange = function () {
            if (xhr.readyState !== 4)
                return;
            let data = null;
            try {
                data = xhr.responseText ? JSON.parse(xhr.responseText) : null;
            } catch (e) {
                data = null;
            }
            callback(xhr.status, data, xhr.responseText);
        };
        xhr.onerror = function () {
            callback(0, null, "network error");
        };
        xhr.ontimeout = function () {
            callback(0, null, "request timed out");
        };
        xhr.send(body === null ? null : JSON.stringify(body));
    }

    function apiError(data, fallback) {
        if (data && data.error && data.error.message)
            return data.error.message;
        return fallback;
    }

    function loadStatus() {
        request("GET", "/v1/status", null, function (code, data) {
            if (code !== 200) {
                indexLabel = "API unavailable";
                return;
            }
            if (data && data.index) {
                indexLabel = data.index.files + " files · " + data.index.chunks + " chunks";
            } else {
                indexLabel = "Index not built";
            }
        });
    }

    function doSearch() {
        const q = searchField.text.trim();
        if (q.length === 0) {
            resultsModel.clear();
            selected = -1;
            preview = null;
            searchStatus = "";
            return;
        }
        const seq = ++searchSeq;
        searchStatus = "Searching…";
        errorText = "";
        request("POST", "/v1/search", {query: q, limit: 30}, function (code, data) {
            if (seq !== searchSeq)
                return;
            if (code !== 200) {
                resultsModel.clear();
                selected = -1;
                preview = null;
                searchStatus = "";
                errorText = apiError(data, "Search failed (" + code + ")");
                return;
            }
            resultsModel.clear();
            const items = (data && data.results) || [];
            for (let i = 0; i < items.length; ++i)
                resultsModel.append(items[i]);
            selected = resultsModel.count > 0 ? 0 : -1;
            searchStatus = resultsModel.count + " result" + (resultsModel.count === 1 ? "" : "s")
                + (data && data.took_ms ? " · " + Math.round(data.took_ms) + " ms" : "");
            if (selected >= 0)
                loadPreview(items[0].path);
            else
                preview = null;
        });
    }

    function loadPreview(path) {
        previewPath = path;
        request("GET", "/v1/preview?path=" + encodeURIComponent(path) + "&chunks=40", null, function (code, data) {
            if (previewPath !== path)
                return;
            if (code !== 200) {
                preview = null;
                errorText = apiError(data, "Preview failed (" + code + ")");
                return;
            }
            preview = data;
            errorText = "";
        });
    }

    function previewText() {
        if (!preview)
            return "";
        const chunks = preview.chunks || [];
        for (let i = 0; i < chunks.length; ++i) {
            if (chunks[i].text && chunks[i].text.length > 0)
                return chunks[i].text;
        }
        return preview.file && preview.file.reason ? preview.file.reason : "";
    }

    function previewSubtitle() {
        if (!preview || !preview.file)
            return "";
        const f = preview.file;
        const chunks = preview.chunks || [];
        const bits = [f.kind, f.ext];
        for (let i = 0; i < chunks.length; ++i) {
            if (chunks[i].page) {
                bits.push("page " + chunks[i].page);
                break;
            }
        }
        if (f.chunk_count)
            bits.push(f.chunk_count + " chunks");
        return bits.filter(function (x) { return x && x.length > 0; }).join(" · ");
    }

    function kindIcon(kind) {
        switch (kind) {
        case "pdf": return "picture_as_pdf";
        case "image": return "image";
        case "audio": return "audiotrack";
        case "video": return "movie";
        case "sheet": return "table_chart";
        case "slide": return "slideshow";
        case "doc": return "description";
        case "code": return "code";
        default: return "article";
        }
    }

    function openPreview() {
        if (preview && preview.file)
            Quickshell.execDetached(["xdg-open", preview.file.path]);
    }

    function copyPreviewPath() {
        if (preview && preview.file)
            Quickshell.clipboardText = preview.file.path;
    }

    Component.onCompleted: {
        DC.Style.theme = App.Theme;
        DC.Style.settings = App.SettingsData;
        DC.I18n.backend = App.I18n;
        DC.Paths.backend = App.Paths;
        DC.Log.backend = AppServices.Log;
        DC.Host.session = AppServices.SessionService;
        DC.Host.cache = App.CacheData;
        DC.Host.files = AppServices.FilesBackend;
        loadStatus();
        searchField.forceActiveFocus();
    }

    ListModel {
        id: resultsModel
    }

    Timer {
        id: searchDebounce
        interval: 180
        repeat: false
        onTriggered: root.doSearch()
    }

    FloatingWindow {
        id: window

        title: "Alkali"
        implicitWidth: 1080
        implicitHeight: 720
        minimumSize: Qt.size(760, 480)
        color: App.Theme.surface
        visible: true

        RowLayout {
            anchors.fill: parent
            anchors.margins: Style.spacingL
            spacing: Style.spacingL

            ColumnLayout {
                Layout.fillWidth: true
                Layout.fillHeight: true
                spacing: Style.spacingM

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Style.spacingM

                    DIcon {
                        name: "search"
                        size: 24
                        color: App.Theme.primary
                    }
                    Text {
                        text: "Alkali"
                        color: App.Theme.surfaceText
                        font.pixelSize: Style.fontSizeLarge
                        font.weight: Style.fontWeightMedium
                    }
                    Item { Layout.fillWidth: true }
                    Text {
                        text: root.indexLabel
                        color: App.Theme.surfaceVariantText
                        font.pixelSize: Style.fontSizeSmall
                    }
                }

                DSearchField {
                    id: searchField

                    Layout.fillWidth: true
                    placeholderText: "Search files by meaning…"

                    onTextChanged: {
                        if (text.length === 0) {
                            resultsModel.clear();
                            root.selected = -1;
                            root.preview = null;
                            root.searchStatus = "";
                        }
                        searchDebounce.restart();
                    }
                    onAccepted: {
                        searchDebounce.stop();
                        root.doSearch();
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    spacing: Style.spacingM

                    DListView {
                        id: resultsList

                        Layout.preferredWidth: 430
                        Layout.fillHeight: true
                        clip: true
                        model: resultsModel

                        delegate: Item {
                            id: row

                            required property int index
                            required property string path
                            required property string title
                            required property var snippet
                            required property string kind

                            width: resultsList.width
                            height: 76

                            Rectangle {
                                anchors.fill: parent
                                anchors.rightMargin: Style.spacingS
                                color: row.index === root.selected ? App.Theme.primaryContainer : "transparent"
                                radius: Style.groupedListOuterRadius
                            }

                            RowLayout {
                                anchors.fill: parent
                                anchors.leftMargin: Style.spacingM
                                anchors.rightMargin: Style.spacingL
                                spacing: Style.spacingM

                                DIcon {
                                    name: root.kindIcon(row.kind)
                                    size: 22
                                    color: row.index === root.selected ? App.Theme.onPrimaryContainer : App.Theme.surfaceVariantText
                                }

                                ColumnLayout {
                                    Layout.fillWidth: true
                                    spacing: 2

                                    Text {
                                        Layout.fillWidth: true
                                        text: row.title || row.path
                                        color: row.index === root.selected ? App.Theme.onPrimaryContainer : App.Theme.surfaceText
                                        font.pixelSize: Style.fontSizeMedium
                                        font.weight: Style.fontWeightMedium
                                        elide: Text.ElideRight
                                    }
                                    Text {
                                        Layout.fillWidth: true
                                        text: row.snippet || row.path
                                        color: row.index === root.selected ? App.Theme.onPrimaryContainer : App.Theme.surfaceVariantText
                                        font.pixelSize: Style.fontSizeSmall
                                        elide: Text.ElideRight
                                    }
                                }
                            }

                            MouseArea {
                                anchors.fill: parent
                                cursorShape: Qt.PointingHandCursor
                                onClicked: {
                                    root.selected = row.index;
                                    root.loadPreview(row.path);
                                }
                            }
                        }
                    }

                    Rectangle {
                        Layout.fillWidth: true
                        Layout.fillHeight: true
                        color: App.Theme.surfaceContainer
                        radius: Style.cornerRadiusL
                        clip: true

                        ColumnLayout {
                            anchors.fill: parent
                            anchors.margins: Style.spacingL
                            spacing: Style.spacingS

                            Text {
                                Layout.fillWidth: true
                                text: root.preview && root.preview.file ? root.preview.file.title : "Select a result"
                                color: App.Theme.surfaceText
                                font.pixelSize: Style.fontSizeLarge
                                font.weight: Style.fontWeightMedium
                                elide: Text.ElideRight
                            }
                            Text {
                                Layout.fillWidth: true
                                text: root.preview && root.preview.file ? root.preview.file.path : "Search your local index. Nothing leaves this machine."
                                color: App.Theme.surfaceVariantText
                                font.pixelSize: Style.fontSizeSmall
                                elide: Text.ElideMiddle
                            }

                            Item {
                                Layout.fillWidth: true
                                Layout.fillHeight: true

                                Image {
                                    anchors.fill: parent
                                    visible: root.previewImage.length > 0
                                    source: root.previewImage
                                    fillMode: Image.PreserveAspectFit
                                    asynchronous: true
                                    cache: false
                                }

                                Flickable {
                                    anchors.fill: parent
                                    visible: root.previewImage.length === 0
                                    clip: true
                                    contentWidth: width
                                    contentHeight: previewBody.implicitHeight
                                    boundsBehavior: Flickable.StopAtBounds

                                    Text {
                                        id: previewBody
                                        width: parent.width
                                        text: root.previewText()
                                        color: App.Theme.surfaceVariantText
                                        font.pixelSize: Style.fontSizeMedium
                                        wrapMode: Text.Wrap
                                        textFormat: Text.PlainText
                                    }
                                }
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Style.spacingS
                                visible: root.preview !== null

                                DButton {
                                    text: "Open"
                                    iconName: "open_in_new"
                                    onClicked: root.openPreview()
                                }
                                DButton {
                                    text: "Copy path"
                                    variant: "outlined"
                                    iconName: "content_copy"
                                    onClicked: root.copyPreviewPath()
                                }
                                Item { Layout.fillWidth: true }
                                Text {
                                    text: root.previewSubtitle()
                                    color: App.Theme.surfaceVariantText
                                    font.pixelSize: Style.fontSizeSmall
                                }
                            }
                        }
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Style.spacingM

                    Text {
                        text: root.searchStatus
                        color: App.Theme.surfaceVariantText
                        font.pixelSize: Style.fontSizeSmall
                    }
                    Item { Layout.fillWidth: true }
                    Text {
                        text: root.errorText
                        color: App.Theme.error
                        font.pixelSize: Style.fontSizeSmall
                        visible: text.length > 0
                    }
                }
            }
        }
    }
}
