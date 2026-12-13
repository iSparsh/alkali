//@ pragma AppId dev.alkali.shell
//@ pragma Env QT_WAYLAND_DISABLE_WINDOWDECORATION=1
//@ pragma Env QSG_RENDER_LOOP=threaded

pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Layouts
import QtQuick.Effects
import Quickshell
import Quickshell.Wayland

ShellRoot {
    id: root

    readonly property string apiURL: {
        const value = Quickshell.env("ALKALI_API_URL");
        return value && value.length > 0 ? value : "http://127.0.0.1:18081";
    }
    readonly property string apiToken: Quickshell.env("ALKALI_API_TOKEN") || ""

    property int selected: -1
    property int searchSeq: 0
    property string lastQuery: ""
    property var preview: null
    property string previewPath: ""
    property string searchStatus: ""
    property string indexLabel: ""
    property string errorText: ""
    property bool searching: false
    property double searchStartedAt: 0

    readonly property string previewImage: {
        if (!preview || !preview.file || preview.file.kind !== "image")
            return "";
        return encodeURI("file://" + preview.file.path);
    }

    QtObject {
        id: pal

        readonly property color surface: "#141414"
        readonly property color surfaceHigh: "#1e1e1e"
        readonly property color field: "#1e1e1e"
        readonly property color hover: "#292929"
        readonly property color selected: "#393939"
        readonly property color primary: "#abb2bf"
        readonly property color primaryHover: "#c2c8d2"
        readonly property color primaryText: "#141414"
        readonly property color text: "#e6e6e6"
        readonly property color muted: "#abb2bf"
        readonly property color outline: "#59858585"
        readonly property color error: "#ff616e"
        readonly property color secondary: "#98c379"
        readonly property color info: "#61afef"
        readonly property int gap: 8
        readonly property int radius: 8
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
        xhr.onerror = function () { callback(0, null, "network error"); };
        xhr.ontimeout = function () { callback(0, null, "request timed out"); };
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
            if (data && data.index)
                indexLabel = data.index.files + " files · " + data.index.chunks + " chunks";
            else
                indexLabel = "Index not built";
        });
    }

    function doSearch() {
        const q = input.text.trim();
        if (q.length === 0) {
            resultsModel.clear();
            selected = -1;
            preview = null;
            searchStatus = "";
            searching = false;
            searchHold.stop();
            return;
        }
        const seq = ++searchSeq;
        searchHold.stop();
        searching = true;
        searchStartedAt = Date.now();
        searchStatus = "Searching…";
        errorText = "";
        request("POST", "/v1/search", {query: q, limit: 30}, function (code, data) {
            if (seq !== searchSeq)
                return;
            finishSearching();
            if (code !== 200) {
                resultsModel.clear();
                selected = -1;
                preview = null;
                searchStatus = "";
                errorText = apiError(data, "Search failed (" + code + ")");
                return;
            }
            lastQuery = q;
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

    function finishSearching() {
        const elapsed = Date.now() - searchStartedAt;
        if (elapsed >= 250) {
            searching = false;
            return;
        }
        searchHold.interval = 250 - elapsed;
        searchHold.restart();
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
        const bits = [f.kind];
        if (f.ext && f.ext.toLowerCase() !== "." + f.kind)
            bits.push(f.ext);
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

    function kindLabel(kind) {
        switch (kind) {
        case "pdf": return "PDF";
        case "image": return "IMG";
        case "audio": return "AUD";
        case "video": return "VID";
        case "sheet": return "XLS";
        case "slide": return "PPT";
        case "doc": return "DOC";
        case "code": return "CODE";
        default: return "TXT";
        }
    }

    function moveSelection(delta) {
        if (resultsModel.count === 0)
            return;
        selected = Math.max(0, Math.min(resultsModel.count - 1, selected + delta));
        results.positionViewAtIndex(selected, ListView.Contain);
        loadPreview(resultsModel.get(selected).path);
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
        loadStatus();
        input.forceActiveFocus();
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

    Timer {
        id: searchHold
        repeat: false
        onTriggered: root.searching = false
    }

    PanelWindow {
        id: overlay

        visible: true
        color: "transparent"
        exclusionMode: ExclusionMode.Ignore
        WlrLayershell.namespace: "alkali"
        WlrLayershell.layer: WlrLayer.Overlay
        WlrLayershell.exclusiveZone: -1
        WlrLayershell.keyboardFocus: WlrKeyboardFocus.Exclusive
        anchors {
            top: true
            bottom: true
            left: true
            right: true
        }
        mask: Region {
            item: card
        }

        Rectangle {
            anchors.fill: parent
            color: "#66000000"
        }

        Rectangle {
            anchors.centerIn: parent
            anchors.verticalCenterOffset: 4
            width: card.width + 6
            height: card.height + 8
            radius: 12
            color: "#000000"
            opacity: 0.45
        }

        Rectangle {
            id: card

            anchors.centerIn: parent
            width: Math.min(parent.width - 40, 675)
            height: Math.min(parent.height - 40, 450)
            radius: 8
            border.width: 1
            border.color: "#2a2a2a"
            gradient: Gradient {
                GradientStop { position: 0; color: "#1a1a1a" }
                GradientStop { position: 1; color: "#101010" }
            }
            layer.enabled: true
            layer.effect: MultiEffect {
                shadowEnabled: true
                shadowBlur: 0.8
                shadowColor: "#cc000000"
                shadowVerticalOffset: 8
                shadowHorizontalOffset: 0
                autoPaddingEnabled: true
            }

            Rectangle {
                anchors.top: parent.top
                anchors.left: parent.left
                anchors.right: parent.right
                height: 1
                color: "#2affffff"
            }
            Rectangle {
                anchors.bottom: parent.bottom
                anchors.left: parent.left
                anchors.right: parent.right
                height: 1
                color: "#66000000"
            }

            ColumnLayout {
                anchors.fill: parent
                anchors.margins: 12
                spacing: pal.gap

                RowLayout {
                    Layout.fillWidth: true
                    spacing: pal.gap

                    Text {
                        text: "Alkali"
                        color: pal.text
                        font.pixelSize: 18
                        font.weight: Font.DemiBold
                    }
                    Item { Layout.fillWidth: true }
                    Text {
                        Layout.maximumWidth: 190
                        text: root.indexLabel
                        color: pal.muted
                        font.pixelSize: 10
                        elide: Text.ElideRight
                    }
                    Rectangle {
                        width: 24
                        height: 24
                        radius: 4
                        color: closeMouse.containsMouse ? pal.hover : "transparent"

                        Text {
                            anchors.centerIn: parent
                            text: "×"
                            color: pal.muted
                            font.pixelSize: 16
                        }
                        MouseArea {
                            id: closeMouse
                            anchors.fill: parent
                            hoverEnabled: true
                            cursorShape: Qt.PointingHandCursor
                            onClicked: Qt.quit()
                        }
                    }
                }

                Rectangle {
                    id: searchBox

                    Layout.fillWidth: true
                    height: 42
                    radius: 8
                    clip: true
                    border.width: input.activeFocus ? 2 : 1
                    border.color: input.activeFocus ? pal.primary : pal.outline
                    gradient: Gradient {
                        GradientStop { position: 0; color: "#202020" }
                        GradientStop { position: 1; color: "#181818" }
                    }

                    Rectangle {
                        anchors.top: parent.top
                        anchors.left: parent.left
                        anchors.right: parent.right
                        height: 1
                        color: "#18ffffff"
                    }

                    Rectangle {
                        id: loadingBar

                        visible: root.searching
                        width: searchBox.width * 0.32
                        height: 3
                        radius: 1
                        color: pal.primary
                        y: searchBox.height - 3
                        z: 10

                        SequentialAnimation {
                            running: root.searching
                            loops: Animation.Infinite
                            NumberAnimation {
                                target: loadingBar
                                property: "x"
                                from: 0
                                to: searchBox.width - loadingBar.width
                                duration: 700
                                easing.type: Easing.InOutQuad
                            }
                            NumberAnimation {
                                target: loadingBar
                                property: "x"
                                from: searchBox.width - loadingBar.width
                                to: 0
                                duration: 700
                                easing.type: Easing.InOutQuad
                            }
                        }
                    }

                    RowLayout {
                        anchors.fill: parent
                        anchors.leftMargin: 12
                        anchors.rightMargin: 8
                        spacing: 6

                        Text {
                            text: "⌕"
                            color: pal.muted
                            font.pixelSize: 18
                        }
                        Item {
                            Layout.fillWidth: true
                            Layout.fillHeight: true

                            TextInput {
                                id: input

                                anchors.fill: parent
                                verticalAlignment: TextInput.AlignVCenter
                                color: pal.text
                                selectionColor: pal.primary
                                selectedTextColor: pal.primaryText
                                font.pixelSize: 14
                                clip: true
                                focus: true

                                onTextChanged: {
                                    searchDebounce.restart();
                                    if (text.length === 0) {
                                        resultsModel.clear();
                                        root.selected = -1;
                                        root.preview = null;
                                        root.searchStatus = "";
                                        root.searching = false;
                                        searchHold.stop();
                                    }
                                }
                                onAccepted: {
                                    searchDebounce.stop();
                                    if (root.lastQuery === text.trim() && resultsModel.count > 0 && root.selected >= 0)
                                        root.openPreview();
                                    else
                                        root.doSearch();
                                }
                                Keys.onDownPressed: function (event) {
                                    root.moveSelection(1);
                                    event.accepted = true;
                                }
                                Keys.onUpPressed: function (event) {
                                    root.moveSelection(-1);
                                    event.accepted = true;
                                }
                                Keys.onEscapePressed: function (event) {
                                    Qt.quit();
                                    event.accepted = true;
                                }
                            }

                            Text {
                                anchors.fill: parent
                                verticalAlignment: Text.AlignVCenter
                                text: "Search files by meaning…"
                                color: pal.muted
                                font.pixelSize: 14
                                visible: input.text.length === 0
                            }
                        }
                        Text {
                            text: "×"
                            color: pal.muted
                            font.pixelSize: 14
                            visible: input.text.length > 0

                            MouseArea {
                                anchors.fill: parent
                                cursorShape: Qt.PointingHandCursor
                                onClicked: {
                                    input.text = "";
                                    input.forceActiveFocus();
                                }
                            }
                        }
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    spacing: pal.gap

                    Item {
                        Layout.preferredWidth: 265
                        Layout.fillHeight: true

                        ListView {
                            id: results

                            anchors.fill: parent
                            clip: true
                            spacing: 2
                            model: resultsModel
                            boundsBehavior: Flickable.StopAtBounds

                            delegate: Item {
                                id: row

                                required property int index
                                required property string path
                                required property string title
                                required property var snippet
                                required property string kind
                                required property real confidence

                                width: results.width
                                height: 58

                                Rectangle {
                                    anchors.fill: parent
                                    radius: 5
                                    color: row.index === root.selected ? pal.selected : (rowMouse.containsMouse ? pal.hover : "transparent")
                                    border.width: row.index === root.selected ? 1 : 0
                                    border.color: "#4a4a4a"
                                }

                                RowLayout {
                                    anchors.fill: parent
                                    anchors.leftMargin: 8
                                    anchors.rightMargin: 8
                                    spacing: 8

                                    Text {
                                        text: root.kindLabel(row.kind)
                                        color: row.index === root.selected ? pal.text : pal.primary
                                        font.pixelSize: 9
                                        font.weight: Font.DemiBold
                                        width: 30
                                        horizontalAlignment: Text.AlignHCenter
                                    }

                                    ColumnLayout {
                                        Layout.fillWidth: true
                                        spacing: 3

                                        Text {
                                            Layout.fillWidth: true
                                            text: row.title || row.path
                                            color: pal.text
                                            font.pixelSize: 12
                                            font.weight: Font.Medium
                                            elide: Text.ElideRight
                                        }
                                        Text {
                                            Layout.fillWidth: true
                                            text: row.snippet || row.path
                                            color: pal.muted
                                            font.pixelSize: 10
                                            elide: Text.ElideRight
                                        }
                                    }

                                    Text {
                                        text: Math.round(row.confidence * 100) + "%"
                                        color: row.index === root.selected ? pal.text : pal.muted
                                        font.pixelSize: 9
                                        width: 30
                                        horizontalAlignment: Text.AlignRight
                                    }
                                }

                                MouseArea {
                                    id: rowMouse
                                    anchors.fill: parent
                                    hoverEnabled: true
                                    cursorShape: Qt.PointingHandCursor
                                    onClicked: {
                                        root.selected = row.index;
                                        root.loadPreview(row.path);
                                    }
                                }
                            }
                        }

                        Column {
                            anchors.centerIn: parent
                            spacing: 4
                            visible: resultsModel.count === 0 && !root.searching && root.lastQuery.length > 0 && root.errorText.length === 0

                            Text {
                                anchors.horizontalCenter: parent.horizontalCenter
                                text: "No results"
                                color: pal.text
                                font.pixelSize: 13
                                font.weight: Font.Medium
                            }
                            Text {
                                anchors.horizontalCenter: parent.horizontalCenter
                                text: "Nothing passed the confidence threshold."
                                color: pal.muted
                                font.pixelSize: 10
                            }
                        }
                    }

                    Rectangle {
                        Layout.fillWidth: true
                        Layout.fillHeight: true
                        radius: 6
                        clip: true
                        border.width: 1
                        border.color: "#2a2a2a"
                        gradient: Gradient {
                            GradientStop { position: 0; color: "#232323" }
                            GradientStop { position: 1; color: "#1a1a1a" }
                        }

                        Rectangle {
                            anchors.top: parent.top
                            anchors.left: parent.left
                            anchors.right: parent.right
                            height: 1
                            color: "#18ffffff"
                        }

                        ColumnLayout {
                            anchors.fill: parent
                            anchors.margins: 10
                            spacing: 4

                            Text {
                                Layout.fillWidth: true
                                text: root.preview && root.preview.file ? root.preview.file.title : "Select a result"
                                color: pal.text
                                font.pixelSize: 14
                                font.weight: Font.DemiBold
                                elide: Text.ElideRight
                            }
                            Text {
                                Layout.fillWidth: true
                                text: root.preview && root.preview.file ? root.preview.file.path : "Local semantic search. Nothing leaves this machine."
                                color: pal.muted
                                font.pixelSize: 9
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
                                        color: pal.muted
                                        font.pixelSize: 11
                                        wrapMode: Text.Wrap
                                        textFormat: Text.PlainText
                                    }
                                }
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: 8
                                visible: root.preview !== null

                                Rectangle {
                                    width: openText.implicitWidth + 18
                                    height: 28
                                    radius: 4
                                    color: openMouse.containsMouse ? pal.primaryHover : pal.primary
                                    border.width: 1
                                    border.color: "#d6dbe3"

                                    Text {
                                        id: openText
                                        anchors.centerIn: parent
                                        text: "Open"
                                        color: pal.primaryText
                                        font.pixelSize: 11
                                        font.weight: Font.Medium
                                    }
                                    MouseArea {
                                        id: openMouse
                                        anchors.fill: parent
                                        hoverEnabled: true
                                        cursorShape: Qt.PointingHandCursor
                                        onClicked: root.openPreview()
                                    }
                                }

                                Rectangle {
                                    width: copyText.implicitWidth + 18
                                    height: 28
                                    radius: 4
                                    color: copyMouse.containsMouse ? pal.hover : "transparent"
                                    border.width: 1
                                    border.color: pal.outline

                                    Text {
                                        id: copyText
                                        anchors.centerIn: parent
                                        text: "Copy path"
                                        color: pal.text
                                        font.pixelSize: 11
                                    }
                                    MouseArea {
                                        id: copyMouse
                                        anchors.fill: parent
                                        hoverEnabled: true
                                        cursorShape: Qt.PointingHandCursor
                                        onClicked: root.copyPreviewPath()
                                    }
                                }

                                Item { Layout.fillWidth: true }
                                Text {
                                    text: root.previewSubtitle()
                                    color: pal.muted
                                    font.pixelSize: 9
                                }
                            }
                        }
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: pal.gap

                    Item {
                        width: 12
                        height: 12
                        visible: root.searching

                        Text {
                            anchors.centerIn: parent
                            text: "◌"
                            color: pal.primary
                            font.pixelSize: 14
                        }
                        RotationAnimation on rotation {
                            running: root.searching
                            from: 0
                            to: 360
                            duration: 850
                            loops: Animation.Infinite
                        }
                    }

                    Text {
                        text: root.searchStatus
                        color: pal.muted
                        font.pixelSize: 10
                    }
                    Item { Layout.fillWidth: true }
                    Text {
                        text: root.errorText
                        color: pal.error
                        font.pixelSize: 10
                        visible: text.length > 0
                    }
                }
            }
        }
    }
}
