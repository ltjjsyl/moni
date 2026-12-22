// swift-tools-version: 5.9
import PackageDescription

let package = Package(
    name: "MoniApp",
    platforms: [
        .macOS(.v13)
    ],
    products: [
        .executable(name: "MoniApp", targets: ["MoniApp"])
    ],
    targets: [
        .executableTarget(
            name: "MoniApp",
            path: "Sources/MoniApp"
        )
    ]
)
