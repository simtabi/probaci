ThisBuild / scalaVersion := "3.7.3"

lazy val root = (project in file("."))
  .settings(name := "shop", libraryDependencies += "org.scalameta" %% "munit" % "1.2.1" % Test)
